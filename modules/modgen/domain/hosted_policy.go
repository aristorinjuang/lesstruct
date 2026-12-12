package modgen

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"slices"
	"strings"
)

const (
	// hostedImportRule reports a blocked import under the hosted policy.
	hostedImportRule = "module-hosted-import"
	// hostedCallRule reports a blocked disk or network call under the hosted
	// policy.
	hostedCallRule = "module-hosted-call"
)

var (
	// hostedBlockedImportExact lists imports forbidden in every Go file under
	// the hosted policy: native code, environment and process introspection,
	// direct network dialers, and test-only scaffolding a generated module
	// never needs.
	hostedBlockedImportExact = []string{
		"C",
		"crypto/tls",
		"flag",
		"go",
		"io/ioutil",
		"log/syslog",
		"os",
		"reflect",
		"runtime",
	}

	// hostedBlockedImportPrefixes covers the subpackages of the exact entries
	// above that ship their own trees (os/exec, go/build, runtime/...).
	hostedBlockedImportPrefixes = []string{
		"go/",
		"os/",
		"runtime/",
	}

	// hostedBlockedNonTestImports lists imports forbidden outside test scope
	// beyond the testing family. Chi's middleware package links
	// net/http/pprof, whose init registers /debug/pprof/* on
	// http.DefaultServeMux — importing it would expose host memory and
	// arguments to any handler the module mounts, which is what blocking
	// Profiler is meant to prevent. The test-dependency family (testify and
	// its pins) is blocked for the same reason: assert wraps os.Stat and
	// spew reflect-dumps unexported fields, defeating the os and reflect
	// bans through packages the go.mod allowlist hands every module. Both
	// go beyond Cloud's verbatim list and are flagged as such in the
	// release notes.
	hostedBlockedNonTestImports = []string{
		"github.com/go-chi/chi/v5/middleware",
	}

	// hostedBlockedNonTestPrefixes covers the test-dependency trees by
	// prefix, so subpackages (testify/assert, testify/require, ...) are
	// refused with the roots.
	hostedBlockedNonTestPrefixes = []string{
		"github.com/stretchr/testify",
		"github.com/stretchr/objx",
		"github.com/davecgh/go-spew",
		"github.com/pmezard/go-difflib",
		"gopkg.in/yaml.v3",
	}

	// hostedBlockedCalls lists the selectors that reach the disk or the
	// network without importing a blocked package, per staying-allowed
	// package. A generated module uses only the collaborators its WithDB and
	// WithLogger options hand it: it never opens databases, walks the
	// filesystem, or dials out on its own. DefaultServeMux, Handle, and
	// HandleFunc are listed because a module could otherwise serve the
	// pprof handlers another import registered; the *FS variants close the
	// same hole through the io/fs adapters.
	hostedBlockedCalls = map[string][]string{
		"net/http": {
			"Get",
			"Post",
			"Head",
			"PostForm",
			"NewRequest",
			"NewRequestWithContext",
			"Client",
			"DefaultClient",
			"Transport",
			"DefaultTransport",
			"ServeFile",
			"FileServer",
			"ServeFileFS",
			"FileServerFS",
			"Dir",
			"Server",
			"ListenAndServe",
			"ListenAndServeTLS",
			"Serve",
			"ServeTLS",
			"ProxyFromEnvironment",
			"DefaultServeMux",
			"Handle",
			"HandleFunc",
		},
		"database/sql": {
			"Open",
			"OpenDB",
		},
		"html/template": {
			"ParseFiles",
			"ParseGlob",
		},
		"text/template": {
			"ParseFiles",
			"ParseGlob",
		},
		"path/filepath": {
			"Walk",
			"WalkDir",
			"Glob",
			"EvalSymlinks",
		},
		"archive/zip": {
			"OpenReader",
		},
		"github.com/go-chi/chi/v5/middleware": {
			"Profiler",
		},
	}

	// hostedMethodCalls names the template constructors that also exist as
	// methods: flagging the selector by name catches tmpl.ParseFiles even
	// though the receiver is not a package qualifier. The Server listener
	// methods need no such fallback: using one requires the already-blocked
	// http.Server type. This over-blocks modules defining their own
	// ParseFiles/ParseGlob; the finding message names templates so the
	// repair loop can rename the method.
	hostedMethodCalls = []string{
		"ParseFiles",
		"ParseGlob",
	}
)

// isHostedTestScope reports whether filepath is test scope for the
// testing-import exemption: _test.go files and everything under testutil/
// run only in a throwaway sandbox.
func isHostedTestScope(filepath string) bool {
	return strings.HasSuffix(filepath, "_test.go") || strings.HasPrefix(filepath, "testutil/")
}

// isHostedCallExempt reports whether the blocked-call scan is skipped for
// filepath. Only _test.go files qualify: testutil/*.go are ordinary files
// that compile into whatever production package imports them, so a helper
// there could smuggle blocked calls into the host binary.
func isHostedCallExempt(filepath string) bool {
	return strings.HasSuffix(filepath, "_test.go")
}

// hostedImportBlocked reports whether path is forbidden under the hosted
// policy. The testing family and the chi middleware package are forbidden
// only outside test scope; every other entry applies to all files including
// tests.
func hostedImportBlocked(path string, isTest bool) bool {
	if !isTest {
		if path == "testing" || strings.HasPrefix(path, "testing/") {
			return true
		}
		if slices.Contains(hostedBlockedNonTestImports, path) {
			return true
		}
		for _, prefix := range hostedBlockedNonTestPrefixes {
			if path == prefix || strings.HasPrefix(path, prefix+"/") {
				return true
			}
		}
	}
	if slices.Contains(hostedBlockedImportExact, path) {
		return true
	}
	for _, prefix := range hostedBlockedImportPrefixes {
		if strings.HasPrefix(path, prefix) {
			return true
		}
	}
	return false
}

// hostedScanFile checks one Go file against the hosted policy: blocked
// imports everywhere (testing, chi middleware, and test dependencies only
// outside test scope), dot imports of watched packages refused outright,
// blocked package-qualified calls in non-test files (_test.go only), and
// the template ParseFiles and ParseGlob methods on any receiver. Uses flag
// every package-qualified use of a blocked name — not only calls — so
// aliases and type references cannot smuggle one in; the bare-call arm
// covers dot-imported templates. Files that do not parse fail closed with
// module-hosted-parse so a permissive inner gate cannot pass an unscanned
// file.
func hostedScanFile(filepath, content string) []Finding {
	findings := make([]Finding, 0, 2)
	isScope := isHostedTestScope(filepath)
	file, err := parser.ParseFile(token.NewFileSet(), filepath, content, parser.ParseComments)
	if err != nil {
		// Fail closed: with a permissive inner gate an unscanned file would
		// otherwise pass with zero findings. Under the default inner the
		// parse error is already reported as module-go-parse; this finding
		// marks the hosted layer as not-run.
		return append(findings, NewFinding("module-hosted-parse", FindingSeverityError, filepath+" was not scanned by the hosted policy: "+err.Error()))
	}
	localNames := make(map[string]string, len(file.Imports))
	for _, imp := range file.Imports {
		path := importPath(imp)
		if hostedImportBlocked(path, isScope) {
			findings = append(findings, NewFinding(hostedImportRule, FindingSeverityError, filepath+" must not import "+path+"; hosted policy forbids host access and exfiltration vectors in generated modules"))
		}
		if imp.Name != nil {
			if imp.Name.Name == "_" {
				continue
			}
			if imp.Name.Name == "." {
				if _, watched := hostedBlockedCalls[path]; watched {
					findings = append(
						findings,
						NewFinding(hostedCallRule, FindingSeverityError, filepath+" must not dot import "+path+"; hosted policy forbids unqualified disk and network access"),
					)
				}
				continue
			}
			localNames[imp.Name.Name] = path
			continue
		}
		base := path
		if idx := strings.LastIndex(base, "/"); idx >= 0 {
			base = base[idx+1:]
		}
		localNames[base] = path
	}
	if isHostedCallExempt(filepath) {
		return findings
	}
	ast.Inspect(file, func(n ast.Node) bool {
		switch node := n.(type) {
		case *ast.SelectorExpr:
			if ident, ok := node.X.(*ast.Ident); ok {
				if path, ok := localNames[ident.Name]; ok {
					if slices.Contains(hostedBlockedCalls[path], node.Sel.Name) {
						findings = append(
							findings,
							NewFinding(hostedCallRule, FindingSeverityError, filepath+" must not use "+path+"."+node.Sel.Name+"; hosted policy forbids disk and network access outside the WithDB handle"),
						)
						return true
					}
				}
			}
			if slices.Contains(hostedMethodCalls, node.Sel.Name) {
				findings = append(
					findings,
					NewFinding(hostedCallRule, FindingSeverityError, filepath+" must not use "+node.Sel.Name+"; hosted policy forbids reading files into templates"),
				)
			}
			return true
		case *ast.CallExpr:
			if ident, ok := node.Fun.(*ast.Ident); ok {
				if slices.Contains(hostedMethodCalls, ident.Name) {
					findings = append(
						findings,
						NewFinding(hostedCallRule, FindingSeverityError, filepath+" must not use "+ident.Name+"; hosted policy forbids reading files into templates"),
					)
				}
			}
			return true
		default:
			return true
		}
	})
	return findings
}

// scanHostedPolicy checks every Go file in the project against the hosted
// policy, in path order so findings stay deterministic.
func scanHostedPolicy(project Project) []Finding {
	findings := make([]Finding, 0)
	for _, filepath := range slices.Sorted(maps.Keys(project.Files)) {
		if !strings.HasSuffix(filepath, ".go") {
			continue
		}
		findings = append(findings, hostedScanFile(filepath, project.Files[filepath])...)
	}
	return findings
}

type hostedPolicyValidator struct {
	inner ProjectValidator
}

// Validate runs the wrapped gate first, then the hosted-policy scan. The
// hosted findings are errors, so the report stays invalid whenever either
// layer objects; inner findings are preserved verbatim.
func (v hostedPolicyValidator) Validate(ctx context.Context, project Project) ValidationReport {
	report := v.inner.Validate(ctx, project)
	extra := scanHostedPolicy(project)
	if len(extra) == 0 {
		return report
	}
	combined := make([]Finding, 0, len(report.Findings)+len(extra))
	combined = append(combined, report.Findings...)
	combined = append(combined, extra...)
	return NewFindingsReport(combined)
}

// NewHostedPolicyValidator builds the opt-in hosted-policy gate: the wrapped
// validator runs first, then the host-environment import and disk/network
// call blocks. A nil inner selects the default validator. The default gate
// is unchanged — hosts that run unreviewed modules in their own process opt
// in here instead.
func NewHostedPolicyValidator(inner ProjectValidator) ProjectValidator {
	if inner == nil {
		inner = NewValidator()
	}
	return hostedPolicyValidator{inner: inner}
}
