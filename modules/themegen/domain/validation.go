package themegen

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template/parse"

	"golang.org/x/net/html"
)

var (
	// ErrInvalidBrief reports an empty or over-long generation brief.
	ErrInvalidBrief = errors.New("invalid brief")
	// ErrInvalidThemeName reports a theme name outside the slug grammar.
	ErrInvalidThemeName = errors.New("invalid theme name")
	// ErrPathNotAllowed reports a theme file path outside the allowlist.
	ErrPathNotAllowed = errors.New("path not allowed")
	// ErrSizeLimitExceeded reports a theme file or total exceeding the caps.
	ErrSizeLimitExceeded = errors.New("size limit exceeded")
	// ErrGenerationFailed reports an AI generation or repair failure.
	ErrGenerationFailed = errors.New("generation failed")
	// ErrOutputBudgetExhausted reports a model that spent its whole output
	// budget on reasoning and returned no content, even after one retry
	// with a larger budget.
	ErrOutputBudgetExhausted = errors.New("output budget exhausted")
	// ErrGenerationTimeout reports a model call that exceeded its time
	// window (derived from its token budget) and was abandoned without a
	// retry.
	ErrGenerationTimeout = errors.New("generation timeout")
	// ErrThemeExists reports an install colliding with an existing theme dir.
	ErrThemeExists = errors.New("theme exists")
	// ErrThemeNotFound reports a lookup for a missing theme.
	ErrThemeNotFound = errors.New("theme not found")
	// ErrThemeActive reports an operation on the live theme (delete,
	// revise, or restore) that would change the served site.
	ErrThemeActive = errors.New("theme active")
	// ErrActivationFailed reports a validation or config-write activation failure.
	ErrActivationFailed = errors.New("activation failed")
	// ErrGenerationUnavailable reports generation without an AI key.
	ErrGenerationUnavailable = errors.New("generation unavailable")
	// ErrInvalidFeedback reports an empty, oversized, or over-long
	// revision feedback list.
	ErrInvalidFeedback = errors.New("invalid feedback")
	// ErrRevisionNotFound reports a restore of a revision that was
	// pruned or never existed.
	ErrRevisionNotFound = errors.New("revision not found")
	// ErrReviseTooLarge reports previous files too large to revise
	// whole within the prompt budget.
	ErrReviseTooLarge = errors.New("previous files too large to revise")
	// ErrThemeNotGenerated reports a revision of a theme that was not
	// generated here (a manually dropped or uploaded theme): only
	// generated themes are revised, because a model round trip cannot
	// carry a manual theme whole.
	ErrThemeNotGenerated = errors.New("theme not generated")
)

const (
	// maxThemeNameRunes bounds the slug length (2–50 runes).
	maxThemeNameRunes = 50
	// minThemeNameRunes is the minimum slug length.
	minThemeNameRunes = 2
	// maxFileBytes caps a single theme file at 512 KiB.
	maxFileBytes = 512 << 10
	// maxTotalBytes caps a theme at 2 MiB total.
	maxTotalBytes = 2 << 20
	// MaxFeedbackItems caps one revision request's feedback list.
	MaxFeedbackItems = 20
	// MaxFeedbackItemRunes caps one feedback item at 500 characters.
	MaxFeedbackItemRunes = 500

	// MaxFileBytes caps a single theme file at 512 KiB. The store mirrors
	// this cap while unpacking so uploads fail fast instead of after write.
	MaxFileBytes = 512 << 10
	// MaxTotalBytes caps a theme at 2 MiB total. The store mirrors this cap
	// while unpacking.
	MaxTotalBytes = 2 << 20

	// templateMarker stands in for a printing template action or template
	// invocation when deriving the static skeleton the tokenizer sees. It is
	// lowercase so case-insensitive comparisons stay simple, and it contains
	// no URL-significant characters so scheme-region checks stay precise. It
	// starts with a letter so a marker in tag position tokenizes as a tag
	// (<x__tmpl__> is a tag; <__tmpl__> is text), and it keeps the historic
	// __tmpl__ substring so embedders matching the old marker keep working.
	templateMarker = "x__tmpl__"
	// maxSkeletons bounds branch expansion per file so adversarial templates
	// cannot turn the scanner itself into a denial of service.
	maxSkeletons = 32
)

var (
	themeNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,49}$`)

	templateActionPattern = regexp.MustCompile(`(?s){{.*?}}`)
	// templateFuncErrPattern extracts the missing function name from a parse
	// error so the scanner can stub it and retry without the host's func map.
	templateFuncErrPattern = regexp.MustCompile(`function "([^"]+)" not defined`)
	// rawtextTagPattern neutralizes every element x/net/html treats as raw
	// text (iframe, noembed, noframes, noscript, plaintext, script, style,
	// textarea, title, xmp) so handlers hidden inside them surface. The
	// trailing class includes "/" so self-closing forms like <xmp/> match.
	rawtextTagPattern = regexp.MustCompile(`(?i)<(/?)(iframe|noembed|noframes|noscript|plaintext|script|style|textarea|title|xmp)([\s/>])`)
	// stringLiteralPattern matches double-quoted, single-quoted, and raw
	// string literals inside template actions.
	stringLiteralPattern = regexp.MustCompile(`"[^"]*"|'[^']*'|` + "`[^`]*`")
)

// isRefusedRawTextElement reports whether tag is a raw-text wrapper generated
// markup must never ship. Browsers parse the contents of xmp, noembed,
// noframes, noscript, and plaintext as markup inside foreign content, so the
// tokenizer's raw-text treatment would hide executable markup from the scan.
func isRefusedRawTextElement(tag string) bool {
	switch tag {
	case "noembed",
		"noframes",
		"noscript",
		"plaintext",
		"xmp":
		return true
	default:
		return false
	}
}

// writeSkeletonNode renders one parse node into its static skeleton: text is
// kept verbatim, printing actions and template invocations become markers,
// comments and break/continue vanish, and control-flow branches are handled
// by the caller.
func writeSkeletonNode(sb *strings.Builder, node parse.Node, takeElse bool) {
	switch n := node.(type) {
	case *parse.TextNode:
		sb.Write(n.Text)
	case *parse.ActionNode:
		// Declaring actions ({{$x := ...}}) output nothing; only printing
		// actions can contribute markup at render time.
		if n.Pipe != nil && len(n.Pipe.Decl) == 0 {
			sb.WriteString(templateMarker)
		}
	case *parse.CommentNode:
		// Renders nothing.
	case *parse.BreakNode, *parse.ContinueNode:
		// Control flow with no output.
	case *parse.IfNode:
		if takeElse {
			writeSkeletonList(sb, n.ElseList, takeElse)
		} else {
			writeSkeletonList(sb, n.List, takeElse)
		}
	case *parse.RangeNode:
		if takeElse {
			writeSkeletonList(sb, n.ElseList, takeElse)
		} else {
			writeSkeletonList(sb, n.List, takeElse)
		}
	case *parse.WithNode:
		if takeElse {
			writeSkeletonList(sb, n.ElseList, takeElse)
		} else {
			writeSkeletonList(sb, n.List, takeElse)
		}
	case *parse.TemplateNode:
		sb.WriteString(templateMarker)
	case *parse.ListNode:
		writeSkeletonList(sb, n, takeElse)
	default:
		sb.WriteString(templateMarker)
	}
}

// writeSkeletonList renders a list node with one branch choice applied to
// every control-flow child: the List side when takeElse is false, the
// ElseList side when true.
func writeSkeletonList(sb *strings.Builder, list *parse.ListNode, takeElse bool) {
	if list == nil {
		return
	}
	for _, child := range list.Nodes {
		writeSkeletonNode(sb, child, takeElse)
	}
}

// skeletonFromTrees renders every parsed tree with one branch choice and
// joins them so top-level content and defined templates are all scanned.
func skeletonFromTrees(trees map[string]*parse.Tree, takeElse bool) string {
	var sb strings.Builder
	for _, name := range slices.Sorted(maps.Keys(trees)) {
		tree := trees[name]
		if tree == nil || tree.Root == nil {
			continue
		}
		writeSkeletonList(&sb, tree.Root, takeElse)
		sb.WriteString("\n")
	}
	return sb.String()
}

// expandListVariants returns every rendering of list as static text with
// printing actions replaced by markers. Control-flow nodes contribute their
// List variants plus their ElseList (or empty) variants; sequential branches
// multiply. The result is capped at maxSkeletons to bound scanner work.
func expandListVariants(list *parse.ListNode) []string {
	if list == nil {
		return []string{""}
	}
	acc := []string{""}
	for _, child := range list.Nodes {
		childVariants := expandNodeVariants(child)
		if len(childVariants) == 0 {
			continue
		}
		if len(acc)*len(childVariants) > maxSkeletons {
			truncated := make([]string, 0, maxSkeletons)
			for _, prefix := range acc {
				for _, v := range childVariants {
					truncated = append(truncated, prefix+v)
					if len(truncated) >= maxSkeletons {
						return truncated
					}
				}
			}
			return truncated
		}
		next := make([]string, 0, len(acc)*len(childVariants))
		for _, prefix := range acc {
			for _, v := range childVariants {
				next = append(next, prefix+v)
			}
		}
		acc = next
	}
	return acc
}

// expandNodeVariants returns every static rendering of one parse node.
func expandNodeVariants(node parse.Node) []string {
	switch n := node.(type) {
	case *parse.TextNode:
		return []string{string(n.Text)}
	case *parse.ActionNode:
		if n.Pipe != nil && len(n.Pipe.Decl) > 0 {
			return []string{""}
		}
		return []string{templateMarker}
	case *parse.CommentNode:
		return []string{""}
	case *parse.BreakNode, *parse.ContinueNode:
		return []string{""}
	case *parse.TemplateNode:
		return []string{templateMarker}
	case *parse.IfNode:
		return expandBranchVariants(n.List, n.ElseList)
	case *parse.RangeNode:
		return expandBranchVariants(n.List, n.ElseList)
	case *parse.WithNode:
		return expandBranchVariants(n.List, n.ElseList)
	case *parse.ListNode:
		return expandListVariants(n)
	default:
		return []string{templateMarker}
	}
}

// expandBranchVariants unions the List variants with the ElseList (or empty)
// variants: a branch renders one side or the other, never both.
func expandBranchVariants(list, elseList *parse.ListNode) []string {
	listVariants := expandListVariants(list)
	elseVariants := expandListVariants(elseList)
	combined := make([]string, 0, len(listVariants)+len(elseVariants))
	combined = append(combined, listVariants...)
	combined = append(combined, elseVariants...)
	if len(combined) > maxSkeletons {
		return combined[:maxSkeletons]
	}
	return combined
}

// parseTemplateTrees parses content without the host's function map by
// stubbing every undefined function the parser reports. Real themes always
// call template functions (t at minimum), so parsing with no funcs would
// always fail and force the degraded fallback. Stubbing keeps branch
// expansion working for real themes; genuine syntax errors still return an
// error so the caller can fall back.
func parseTemplateTrees(content string) (map[string]*parse.Tree, error) {
	funcs := map[string]any{}
	for range 100 {
		trees, err := parse.Parse("scan", content, "{{", "}}", funcs)
		if err == nil {
			return trees, nil
		}
		match := templateFuncErrPattern.FindStringSubmatch(err.Error())
		if len(match) != 2 {
			return nil, err
		}
		if _, ok := funcs[match[1]]; ok {
			return nil, err
		}
		funcs[match[1]] = func(...any) any { return nil }
	}
	return nil, errors.New("too many template functions to stub")
}

// isErasedTemplateAction reports whether a {{...}} action renders nothing so
// the fallback skeleton must erase it instead of marking it: comments,
// control-flow keywords, and variable declarations/assignments. Printing
// actions (field access, function calls, template invocations) return false
// so they become markers.
func isErasedTemplateAction(inner string) bool {
	trimmed := strings.TrimSpace(inner)
	if after, ok := strings.CutPrefix(trimmed, "-"); ok {
		trimmed = strings.TrimSpace(after)
	}
	if before, ok := strings.CutSuffix(trimmed, "-"); ok {
		trimmed = strings.TrimSpace(before)
	}
	if trimmed == "" {
		return true
	}
	if strings.HasPrefix(trimmed, "/*") {
		return true
	}
	first := trimmed
	if idx := strings.IndexAny(trimmed, " \t\n\r\f\v"); idx >= 0 {
		first = trimmed[:idx]
	}
	switch first {
	case "if",
		"else",
		"end",
		"range",
		"with",
		"define",
		"block",
		"break",
		"continue":
		return true
	default:
	}
	if strings.HasPrefix(trimmed, "$") && strings.Contains(trimmed, "=") {
		return true
	}
	return false
}

// fallbackSkeleton derives a conservative skeleton when the template does not
// parse: only printing actions become markers; control-flow, declarations,
// and comments vanish. Marking control-flow would plant markers in attribute
// name position (class="card"{{if}} loading=...) and falsely refuse static
// conditional attributes.
func fallbackSkeleton(content string) string {
	return templateActionPattern.ReplaceAllStringFunc(content, func(match string) string {
		if len(match) < 4 {
			return templateMarker
		}
		if isErasedTemplateAction(match[2 : len(match)-2]) {
			return ""
		}
		return templateMarker
	})
}

// templateSkeletons derives the static skeletons the tokenizer checks.
// Branch expansion enumerates List/Else combinations (capped) so handlers
// forged across branches surface in at least one skeleton; the all-true and
// all-false single-branch renders are always included so handlers inside any
// branch and names forged by skipping branches are both caught. Unparsable
// files fall back to one marker-substituted skeleton; the parse gate refuses
// them, so over-flagging there is safe.
func templateSkeletons(content string) []string {
	trees, err := parseTemplateTrees(content)
	if err != nil {
		return []string{fallbackSkeleton(content)}
	}
	seen := map[string]bool{}
	skeletons := []string{}
	add := func(s string) {
		if seen[s] {
			return
		}
		seen[s] = true
		skeletons = append(skeletons, s)
	}
	for _, name := range slices.Sorted(maps.Keys(trees)) {
		tree := trees[name]
		if tree == nil || tree.Root == nil {
			continue
		}
		for _, v := range expandListVariants(tree.Root) {
			add(v)
			if len(skeletons) >= maxSkeletons {
				break
			}
		}
		if len(skeletons) >= maxSkeletons {
			break
		}
	}
	add(skeletonFromTrees(trees, false))
	add(skeletonFromTrees(trees, true))
	return skeletons
}

// stripURLNoise lowercases and removes the whitespace and control characters
// browsers ignore inside URL schemes (tabs and newlines are dropped anywhere
// in a URL, so java\tScript: still matches) while keeping regular spaces:
// "java script:" in prose is not a scheme.
func stripURLNoise(s string) string {
	lowered := strings.ToLower(s)
	return strings.Map(func(r rune) rune {
		if r == '\t' || r == '\n' || r == '\f' || r == '\r' || r == '\v' {
			return -1
		}
		if r < 0x20 || r == 0x7f {
			return -1
		}
		return r
	}, lowered)
}

// containsJavaScriptURL reports whether s carries a javascript: scheme after
// entity decoding and noise stripping.
func containsJavaScriptURL(s string) bool {
	return strings.Contains(stripURLNoise(html.UnescapeString(s)), "javascript:")
}

// isDynamicDangerousURL reports whether a skeleton URL value builds its
// scheme from template output: a marker sits in the scheme region (before the
// first :, /, ?, or #) alongside static scheme text. Pure-data values (only
// markers) and markers after a static allowlisted scheme stay legal so
// /posts/{{.Slug}} and https://host/{{.X}} keep passing.
func isDynamicDangerousURL(value string) bool {
	lowered := strings.ToLower(html.UnescapeString(value))
	if !strings.Contains(lowered, templateMarker) {
		return false
	}
	end := len(lowered)
	for _, sep := range []string{":", "/", "?", "#"} {
		if idx := strings.Index(lowered, sep); idx >= 0 && idx < end {
			end = idx
		}
	}
	region := lowered[:end]
	if !strings.Contains(region, templateMarker) {
		return false
	}
	static := strings.ReplaceAll(region, templateMarker, "")
	return strings.TrimSpace(static) != ""
}

// actionHidesJSURL reports whether any template action hides a javascript:
// string literal (e.g. {{"javascript:alert(1)"}}): the skeleton shows only a
// marker there, so the literal must be inspected in the action text.
func actionHidesJSURL(content string) bool {
	trees, err := parseTemplateTrees(content)
	if err != nil {
		return false
	}
	for _, tree := range trees {
		if tree == nil || tree.Root == nil {
			continue
		}
		if treeHidesJSURL(tree.Root) {
			return true
		}
	}
	return false
}

// treeHidesJSURL walks one list for action literals carrying javascript:.
func treeHidesJSURL(list *parse.ListNode) bool {
	if list == nil {
		return false
	}
	for _, child := range list.Nodes {
		switch n := child.(type) {
		case *parse.ActionNode:
			for _, m := range stringLiteralPattern.FindAllString(n.String(), -1) {
				unquoted := strings.Trim(m, `"'`+"`")
				if strings.Contains(stripURLNoise(unquoted), "javascript:") {
					return true
				}
			}
		case *parse.IfNode:
			if treeHidesJSURL(n.List) || treeHidesJSURL(n.ElseList) {
				return true
			}
		case *parse.RangeNode:
			if treeHidesJSURL(n.List) || treeHidesJSURL(n.ElseList) {
				return true
			}
		case *parse.WithNode:
			if treeHidesJSURL(n.List) || treeHidesJSURL(n.ElseList) {
				return true
			}
		case *parse.ListNode:
			if treeHidesJSURL(n) {
				return true
			}
		default:
		}
	}
	return false
}

// hasInlineHandler reports whether markup contains an inline event handler
// attribute (onload=, onclick=, ...). It tokenizes with x/net/html so every
// attribute separator counts: <svg/onload=...> is a working handler with no
// whitespace before "on". Attribute names are lowercased by the tokenizer;
// data-once and class="... on-sale" never match because the name itself must
// start with "on" followed only by ASCII letters. Names that complete at
// render time (on{{.Event}}) are flagged because the rendered output would
// be a handler. Branch skeletons expose handlers forged across control flow
// (o{{if}}z{{end}}nerror renders onerror on the empty branch) while keeping
// legitimate conditional attributes ({{if}}required{{end}} renders required
// or nothing, neither a handler).
func hasInlineHandler(content string) bool {
	for _, skeleton := range templateSkeletons(content) {
		if scanInlineHandler(skeleton) {
			return true
		}
		sanitized := rawtextTagPattern.ReplaceAllString(skeleton, "<${1}div${3}")
		if sanitized != skeleton && scanInlineHandler(sanitized) {
			return true
		}
	}
	return false
}

func scanInlineHandler(content string) bool {
	tokenizer := html.NewTokenizer(strings.NewReader(content))
	for {
		token := tokenizer.Next()
		if token == html.ErrorToken {
			return false
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		_, hasAttr := tokenizer.TagName()
		if !hasAttr {
			continue
		}
		for {
			key, _, more := tokenizer.TagAttr()
			lowered := strings.ToLower(string(key))
			if len(lowered) > 2 && strings.HasPrefix(lowered, "on") {
				if strings.Contains(lowered, "{{") || strings.Contains(lowered, "}}") || strings.Contains(lowered, templateMarker) {
					return true
				}
				lettersOnly := true
				for _, r := range lowered[2:] {
					if r < 'a' || r > 'z' {
						lettersOnly = false
						break
					}
				}
				if lettersOnly {
					return true
				}
			}
			if !more {
				break
			}
		}
	}
}

// hasDangerousSrcdoc reports whether markup embeds an executable document in
// a srcdoc attribute: entity-decoded script elements, inline handlers, or
// javascript: URLs. Browsers decode and parse srcdoc as a document, so the
// scan must look inside it. Branch skeletons expose payloads forged across
// template actions; a marker inside srcdoc is itself dynamic markup.
func hasDangerousSrcdoc(content string) bool {
	for _, skeleton := range templateSkeletons(content) {
		if scanDangerousSrcdoc(skeleton) {
			return true
		}
		sanitized := rawtextTagPattern.ReplaceAllString(skeleton, "<${1}div${3}")
		if sanitized != skeleton && scanDangerousSrcdoc(sanitized) {
			return true
		}
	}
	return false
}

func scanDangerousSrcdoc(content string) bool {
	tokenizer := html.NewTokenizer(strings.NewReader(content))
	for {
		token := tokenizer.Next()
		if token == html.ErrorToken {
			return false
		}
		if token != html.StartTagToken && token != html.SelfClosingTagToken {
			continue
		}
		_, hasAttr := tokenizer.TagName()
		if !hasAttr {
			continue
		}
		for {
			key, val, more := tokenizer.TagAttr()
			if strings.ToLower(string(key)) == "srcdoc" {
				decoded := html.UnescapeString(string(val))
				if strings.Contains(strings.ToLower(decoded), templateMarker) {
					return true
				}
				lowered := strings.ToLower(decoded)
				if strings.Contains(lowered, "<script") {
					return true
				}
				if hasInlineHandler(decoded) {
					return true
				}
				if strings.Contains(stripURLNoise(decoded), "javascript:") {
					return true
				}
			}
			if !more {
				break
			}
		}
	}
}

// scanSkeletonFlags tokenizes one skeleton and reports the executable
// signals it carries: a script element (or a dynamic tag that strips to
// one), a refused raw-text wrapper, a dynamic tag or attribute name, and a
// javascript: URL (static or split across template output).
func scanSkeletonFlags(skeleton string) (hasScript, hasRawText, hasDynamicAttr, hasJSURL bool) {
	for _, doc := range []string{skeleton, rawtextTagPattern.ReplaceAllString(skeleton, "<${1}div${3}")} {
		tokenizer := html.NewTokenizer(strings.NewReader(doc))
		for {
			token := tokenizer.Next()
			if token == html.ErrorToken {
				break
			}
			if token != html.StartTagToken && token != html.SelfClosingTagToken {
				continue
			}
			rawTag, hasAttr := tokenizer.TagName()
			tag := strings.ToLower(string(rawTag))
			if strings.Contains(tag, templateMarker) || strings.Contains(tag, "{{") || strings.Contains(tag, "}}") {
				hasDynamicAttr = true
				stripped := strings.ReplaceAll(tag, templateMarker, "")
				stripped = templateActionPattern.ReplaceAllString(stripped, "")
				if strings.TrimSpace(stripped) == "script" {
					hasScript = true
				}
			} else {
				if tag == "script" {
					hasScript = true
				}
				if isRefusedRawTextElement(tag) {
					hasRawText = true
				}
			}
			if !hasAttr {
				if tag == "" {
					continue
				}
				if isRefusedRawTextElement(tag) {
					hasRawText = true
				}
				continue
			}
			for {
				key, val, more := tokenizer.TagAttr()
				name := strings.ToLower(string(key))
				value := string(val)
				if strings.Contains(name, templateMarker) || strings.Contains(name, "{{") || strings.Contains(name, "}}") {
					// Dynamic on* names are reported as handlers, not as
					// generic dynamic attributes, so on{{.Event}} keeps its
					// single template-handler finding.
					if len(name) <= 2 || !strings.HasPrefix(name, "on") {
						hasDynamicAttr = true
					}
				}
				if isRefusedRawTextElement(tag) {
					hasRawText = true
				}
				if isURLAttribute(name) {
					if containsJavaScriptURL(value) || isDynamicDangerousURL(value) {
						hasJSURL = true
					}
				}
				if !more {
					break
				}
			}
		}
	}
	return hasScript, hasRawText, hasDynamicAttr, hasJSURL
}

// isURLAttribute reports whether an attribute carries a URL that can execute
// script: navigation, loading, form, and frame targets.
func isURLAttribute(name string) bool {
	switch name {
	case "href",
		"src",
		"xlink:href",
		"srcset",
		"poster",
		"data",
		"action",
		"formaction",
		"cite",
		"longdesc",
		"background":
		return true
	default:
		return false
	}
}

// mergeScanFindings appends scanned findings to a validation report,
// deduping on rule and message so a validator that already includes the scan
// never double-reports.
func mergeScanFindings(report ValidationReport, scanned []Finding) ValidationReport {
	if len(scanned) == 0 {
		return report
	}
	seen := make(map[string]struct{}, len(report.Findings)+len(scanned))
	for _, finding := range report.Findings {
		seen[finding.Rule+"\x00"+finding.Message] = struct{}{}
	}
	combined := make([]Finding, 0, len(report.Findings)+len(scanned))
	combined = append(combined, report.Findings...)
	for _, finding := range scanned {
		if _, ok := seen[finding.Rule+"\x00"+finding.Message]; ok {
			continue
		}
		combined = append(combined, finding)
	}
	return NewFindingsReport(combined)
}

func isReservedThemeName(name string) bool {
	switch name {
	case "default", "theme-default", "theme-storefront":
		return true
	default:
		return false
	}
}

// isAllowedThemePath reports whether a relative theme path is installable:
// static/, templates/, root/ prefixes plus the bare manifest/readme files.
// Dotfiles, absolute paths, and parent traversals are rejected.
func isAllowedThemePath(path string) bool {
	if path == "" {
		return false
	}
	if strings.HasPrefix(path, "/") {
		return false
	}
	if strings.Contains(path, "..") {
		return false
	}
	if strings.Contains(path, "\\") {
		return false
	}
	for segment := range strings.SplitSeq(path, "/") {
		if strings.HasPrefix(segment, ".") {
			return false
		}
		if segment == "" {
			return false
		}
	}
	if path == "README.md" || path == "LICENSE" || path == "theme.json" {
		return true
	}
	for _, prefix := range []string{"static/", "templates/", "root/"} {
		if strings.HasPrefix(path, prefix) && len(path) > len(prefix) {
			return true
		}
	}
	return false
}

// isScannableMarkup reports whether a theme path can reach a visitor as
// executable markup: page templates, installable same-origin HTML, and
// static SVG (script-capable when embedded via object or embed).
func isScannableMarkup(path string) bool {
	if strings.HasPrefix(path, "templates/") && strings.HasSuffix(path, ".html") {
		return true
	}
	if strings.HasPrefix(path, "static/") && (strings.HasSuffix(path, ".html") || strings.HasSuffix(path, ".svg")) {
		return true
	}
	return false
}

// HasInlineHandler reports whether markup contains an inline event handler.
// It is the exported gate for embedders that scan rendered output: the
// source scan cannot see handlers assembled at render time.
func HasInlineHandler(content string) bool {
	return hasInlineHandler(content)
}

// TemplateSkeletons derives the static skeletons the markup scan tokenizes:
// branch expansion with printing actions replaced by markers. Embedders reuse
// it for their own URL rules so template-split payloads cannot hide between
// the static and sanitized passes.
func TemplateSkeletons(content string) []string {
	return templateSkeletons(content)
}

// IsRefusedRawTextElement reports whether tag is a raw-text wrapper generated
// markup must never ship: xmp, noembed, noframes, noscript, or plaintext.
func IsRefusedRawTextElement(tag string) bool {
	return isRefusedRawTextElement(strings.ToLower(strings.TrimSpace(tag)))
}

// ValidateThemeName reports whether name is an installable theme slug:
// lowercase alphanumerics and dashes, 2–50 runes, not reserved.
func ValidateThemeName(name string) error {
	trimmed := strings.TrimSpace(name)
	if trimmed == "" {
		return ErrInvalidThemeName
	}
	runes := len([]rune(trimmed))
	if runes < minThemeNameRunes || runes > maxThemeNameRunes {
		return ErrInvalidThemeName
	}
	if !themeNamePattern.MatchString(trimmed) {
		return ErrInvalidThemeName
	}
	if isReservedThemeName(trimmed) {
		return ErrInvalidThemeName
	}
	return nil
}

// ValidateThemeFiles enforces the v1 theme contract: at least one of
// static/base.css or static/style.css, allowlisted paths only, per-file
// 512 KiB and 2 MiB total caps.
func ValidateThemeFiles(files map[string]string) error {
	if len(files) == 0 {
		return ErrPathNotAllowed
	}
	var total int
	var hasCSS bool
	for path, content := range files {
		if !isAllowedThemePath(path) {
			return ErrPathNotAllowed
		}
		size := len(content)
		if size > maxFileBytes {
			return ErrSizeLimitExceeded
		}
		total += size
		if total > maxTotalBytes {
			return ErrSizeLimitExceeded
		}
		if path == "static/base.css" || path == "static/style.css" {
			hasCSS = true
		}
	}
	if !hasCSS {
		return ErrPathNotAllowed
	}
	return nil
}

// ValidateBrief enforces the generation brief contract: non-empty and
// capped at 5,000 runes; style is a free-form preset hint. A pinned name,
// when present, must be an installable theme slug so generation fails fast
// instead of installing under a name nobody asked for.
func ValidateBrief(brief Brief) error {
	trimmed := strings.TrimSpace(brief.Description)
	if trimmed == "" {
		return ErrInvalidBrief
	}
	if len([]rune(trimmed)) > maxBriefRunes {
		return ErrInvalidBrief
	}
	if brief.Name != "" {
		if err := ValidateThemeName(brief.Name); err != nil {
			return err
		}
	}
	return nil
}

// ValidateFeedback enforces the revision feedback contract: 1 to
// MaxFeedbackItems items, each 1 to MaxFeedbackItemRunes characters once
// trimmed. It returns the trimmed copy the model and the manifest see.
func ValidateFeedback(feedback []string) ([]string, error) {
	if len(feedback) == 0 || len(feedback) > MaxFeedbackItems {
		return nil, ErrInvalidFeedback
	}
	trimmed := make([]string, 0, len(feedback))
	for _, item := range feedback {
		item = strings.TrimSpace(item)
		if item == "" || len([]rune(item)) > MaxFeedbackItemRunes {
			return nil, ErrInvalidFeedback
		}
		trimmed = append(trimmed, item)
	}
	return trimmed, nil
}

// ScanGeneratedThemeFiles flags executable content a generated theme must
// not ship: script elements, inline event handlers, and javascript: URLs in
// renderable markup, dynamic tag and attribute names assembled at render
// time, raw-text wrappers whose contents browsers parse as markup, plus any
// root/ file (served from the site origin).
// It runs only on the generation path — manual operator themes are trusted
// and pass through boot, reload, and activation with structural validation
// alone — so every finding means the model added something the repair loop
// must remove. Paths iterate sorted so findings (and repair prompts) are
// deterministic.
func ScanGeneratedThemeFiles(files map[string]string) []Finding {
	findings := make([]Finding, 0, 4)
	for _, path := range slices.Sorted(maps.Keys(files)) {
		if strings.HasPrefix(path, "root/") {
			findings = append(findings, NewFinding("theme-root-file", FindingSeverityError, path+" must not live under root/ in a generated theme"))
			continue
		}
		if !isScannableMarkup(path) {
			continue
		}
		content := files[path]
		var hasScript, hasRawText, hasDynamicAttr, hasJSURL bool
		for _, skeleton := range templateSkeletons(content) {
			sScript, sRaw, sDyn, sJS := scanSkeletonFlags(skeleton)
			hasScript = hasScript || sScript
			hasRawText = hasRawText || sRaw
			hasDynamicAttr = hasDynamicAttr || sDyn
			hasJSURL = hasJSURL || sJS
		}
		if containsJavaScriptURL(content) || actionHidesJSURL(content) {
			hasJSURL = true
		}
		hasSrcdoc := hasDangerousSrcdoc(content)
		if hasScript {
			findings = append(findings, NewFinding("template-script", FindingSeverityError, path+" contains a <script> element; generated markup must not add scripts"))
		}
		if hasSrcdoc {
			findings = append(findings, NewFinding("template-script", FindingSeverityError, path+" embeds an executable document in srcdoc; generated markup must not add scripts"))
		}
		if hasInlineHandler(content) {
			findings = append(findings, NewFinding("template-handler", FindingSeverityError, path+" contains an inline event handler; generated markup must not add handlers"))
		}
		if hasJSURL {
			findings = append(findings, NewFinding("template-js-url", FindingSeverityError, path+" contains a javascript: URL; generated markup must not use them"))
		}
		if hasRawText {
			findings = append(findings, NewFinding("template-raw-text", FindingSeverityError, path+" must not use raw-text wrappers; browsers parse their contents as markup"))
		}
		if hasDynamicAttr {
			findings = append(findings, NewFinding("template-dynamic-attr", FindingSeverityError, path+" must not build tag or attribute names from template output"))
		}
	}
	return findings
}
