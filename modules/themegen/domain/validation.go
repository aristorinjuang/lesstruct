package themegen

import (
	"errors"
	"maps"
	"regexp"
	"slices"
	"strings"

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
	// ErrThemeExists reports an install colliding with an existing theme dir.
	ErrThemeExists = errors.New("theme exists")
	// ErrThemeNotFound reports a lookup for a missing theme.
	ErrThemeNotFound = errors.New("theme not found")
	// ErrThemeActive reports a delete while the theme is active.
	ErrThemeActive = errors.New("theme active")
	// ErrActivationFailed reports a validation or config-write activation failure.
	ErrActivationFailed = errors.New("activation failed")
	// ErrGenerationUnavailable reports generation without an AI key.
	ErrGenerationUnavailable = errors.New("generation unavailable")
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

	// MaxFileBytes caps a single theme file at 512 KiB. The store mirrors
	// this cap while unpacking so uploads fail fast instead of after write.
	MaxFileBytes = 512 << 10
	// MaxTotalBytes caps a theme at 2 MiB total. The store mirrors this cap
	// while unpacking.
	MaxTotalBytes = 2 << 20
)

var (
	themeNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,49}$`)

	templateActionPattern = regexp.MustCompile(`(?s){{.*?}}`)
	rawtextTagPattern     = regexp.MustCompile(`(?i)<(/?)(script|style|textarea|title)([\s>])`)
)

// sanitizeForHandlerScan removes Go template actions and neutralizes rawtext
// elements so handlers hidden behind conditional tags cannot evade the
// tokenizer. <style>/<textarea>/<title> switch x/net/html to raw-text mode;
// replacing them with divs reveals handlers inside for the second pass.
func sanitizeForHandlerScan(content string) string {
	stripped := templateActionPattern.ReplaceAllString(content, "")
	return rawtextTagPattern.ReplaceAllString(stripped, "<$1div$3")
}

// hasInlineHandler reports whether markup contains an inline event handler
// attribute (onload=, onclick=, ...). It tokenizes with x/net/html so every
// attribute separator counts: <svg/onload=...> is a working handler with no
// whitespace before "on". Attribute names are lowercased by the tokenizer;
// data-once and class="... on-sale" never match because the name itself must
// start with "on" followed only by ASCII letters. Names that complete at
// render time (on{{.Event}}) are flagged because the rendered output would
// be a handler. A second pass scans template actions stripped and rawtext
// elements neutralized so conditional <style> wrappers cannot hide a handler.
func hasInlineHandler(content string) bool {
	if scanInlineHandler(content) {
		return true
	}
	sanitized := sanitizeForHandlerScan(content)
	if sanitized != content {
		return scanInlineHandler(sanitized)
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
				if strings.Contains(lowered, "{{") || strings.Contains(lowered, "}}") {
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
// scan must look inside it.
func hasDangerousSrcdoc(content string) bool {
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
				lowered := strings.ToLower(decoded)
				if strings.Contains(lowered, "<script") {
					return true
				}
				if hasInlineHandler(decoded) {
					return true
				}
				stripped := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(lowered, "\t", ""), "\n", ""), "\r", "")
				if strings.Contains(stripped, "javascript:") {
					return true
				}
			}
			if !more {
				break
			}
		}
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
// capped at 5,000 runes; style is a free-form preset hint.
func ValidateBrief(brief Brief) error {
	trimmed := strings.TrimSpace(brief.Description)
	if trimmed == "" {
		return ErrInvalidBrief
	}
	if len([]rune(trimmed)) > maxBriefRunes {
		return ErrInvalidBrief
	}
	return nil
}

// ScanGeneratedThemeFiles flags executable content a generated theme must
// not ship: script elements, inline event handlers, and javascript: URLs in
// renderable markup, plus any root/ file (served from the site origin).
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
		lowered := strings.ToLower(content)
		if strings.Contains(lowered, "<script") {
			findings = append(findings, NewFinding("template-script", FindingSeverityError, path+" contains a <script> element; generated markup must not add scripts"))
		}
		if hasInlineHandler(content) {
			findings = append(findings, NewFinding("template-handler", FindingSeverityError, path+" contains an inline event handler; generated markup must not add handlers"))
		}
		stripped := strings.ReplaceAll(strings.ReplaceAll(strings.ReplaceAll(lowered, "\t", ""), "\n", ""), "\r", "")
		if strings.Contains(stripped, "javascript:") {
			findings = append(findings, NewFinding("template-js-url", FindingSeverityError, path+" contains a javascript: URL; generated markup must not use them"))
		} else if hasDangerousSrcdoc(content) {
			findings = append(findings, NewFinding("template-script", FindingSeverityError, path+" embeds an executable document in srcdoc; generated markup must not add scripts"))
		}
	}
	return findings
}
