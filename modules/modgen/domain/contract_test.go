package modgen_test

import (
	"context"
	"go/ast"
	"go/parser"
	"go/token"
	"maps"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	_ modgen.ProjectValidator = modgen.NewValidator()
	_ modgen.ProjectValidator = modgen.NewValidatorWithKernelVersion("v0.0.0")

	_ func() modgen.ProjectValidator                        = modgen.NewValidator
	_ func(string) modgen.ProjectValidator                  = modgen.NewValidatorWithKernelVersion
	_ func(modgen.ProjectValidator) modgen.ProjectValidator = modgen.NewHostedPolicyValidator
	_ func(map[string]string) []modgen.Finding              = modgen.ScanGeneratedProjectFiles
	_ func(map[string]string) error                         = modgen.ValidateProjectFiles
	_ func() string                                         = modgen.HostedPolicyText
	_ func(string, string, string) modgen.Finding           = modgen.NewFinding
	_ func(bool, []modgen.Finding) modgen.ValidationReport  = modgen.NewValidationReport
	_ func([]modgen.Finding) modgen.ValidationReport        = modgen.NewFindingsReport
)

// contractRuleCodes is the golden list of validator rule codes: every
// "module-…" string literal in the domain's non-test source. A new rule fails
// TestContractRuleCodes until it is listed here, so the diff of this list
// between tags is the release-notes "Module contract" list. Never remove or
// rename an entry in a patch release.
var contractRuleCodes = []string{
	"module-contract",
	"module-files",
	"module-go-cgo",
	"module-go-deps",
	"module-go-empty",
	"module-go-exec",
	"module-go-internal",
	"module-go-kernel",
	"module-go-kernel-pin",
	"module-go-layer",
	"module-go-mod",
	"module-go-net",
	"module-go-package",
	"module-go-parse",
	"module-go-plugin",
	"module-go-replace",
	"module-go-syscall",
	"module-go-unsafe",
	"module-hosted-call",
	"module-hosted-import",
	"module-hosted-parse",
	"module-httpx",
	"module-js-url",
	"module-linkname",
	"module-migration-fk",
	"module-migration-idempotent",
	"module-migration-statement",
	"module-name",
	"module-surfaces",
	"module-tier",
}

// contractReservedNames pins the reserved module names: adding a first-party
// module extends isReservedProjectName, and this list must grow with it so
// generated modules can never collide with a shipped module.
var contractReservedNames = []string{
	"kernel",
	"main",
	"test",
	"example",
	"default",
	"modgen",
	"adminpanel",
	"assistant",
	"auth",
	"cart",
	"catalog",
	"comments",
	"importers",
	"media",
	"orders",
	"payments",
	"plugingen",
	"privacy",
	"reactions",
	"seo",
	"sitessr",
	"speech",
	"textgen",
	"themedefault",
	"themestorefront",
	"themegen",
	"users",
	"posttypesbasic",
}

func contractRuleCodesInSource(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	dir := filepath.Dir(file)
	if _, err := os.Stat(dir); err != nil {
		t.Skipf("domain source not readable at %s: %v", dir, err)
	}
	entries, err := os.ReadDir(dir)
	require.NoError(t, err)
	seen := make(map[string]struct{})
	for _, entry := range entries {
		name := entry.Name()
		if entry.IsDir() {
			continue
		}
		if !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		src, err := os.ReadFile(filepath.Join(dir, name))
		require.NoError(t, err)
		parsed, err := parser.ParseFile(token.NewFileSet(), name, src, 0)
		require.NoError(t, err)
		ast.Inspect(parsed, func(n ast.Node) bool {
			lit, ok := n.(*ast.BasicLit)
			if !ok || lit.Kind != token.STRING {
				return true
			}
			unquoted, err := strconv.Unquote(lit.Value)
			if err != nil {
				return true
			}
			if strings.HasPrefix(unquoted, "module-") {
				seen[unquoted] = struct{}{}
			}
			return true
		})
	}
	return slices.Sorted(maps.Keys(seen))
}

func TestContractRuleCodes(t *testing.T) {
	assert.Equal(t, contractRuleCodes, contractRuleCodesInSource(t))
}

func TestContractExportedSurface(t *testing.T) {
	project := modgen.NewProject(
		"forum",
		[]string{"routes"},
		map[string]string{"module.go": "package forum"},
		"Rationale.",
	)
	assert.Equal(t, "forum", project.Name)
	assert.Equal(t, []string{"routes"}, project.Surfaces)
	assert.Equal(t, "Rationale.", project.Rationale)

	finding := modgen.NewFinding(
		"module-contract",
		modgen.FindingSeverityError,
		"message",
	)
	assert.Equal(t, "module-contract", finding.Rule)
	assert.Equal(t, modgen.FindingSeverityError, finding.Severity)

	report := modgen.NewValidationReport(true, []modgen.Finding{finding})
	assert.True(t, report.Valid)
	assert.Equal(t, []modgen.Finding{finding}, report.Findings)

	derived := modgen.NewFindingsReport([]modgen.Finding{finding})
	assert.False(t, derived.Valid)
}

func TestContractConstructorNames(t *testing.T) {
	tests := []struct {
		name     string
		moduleGo string
		wantErr  bool
	}{
		{
			name:     "error - missing New constructor",
			moduleGo: strings.Replace(reportModuleGo, "func New(", "func Build(", 1),
			wantErr:  false,
		},
		{
			name:     "error - missing WithLogger option",
			moduleGo: strings.Replace(reportModuleGo, "func WithLogger(", "func WithLog(", 1),
			wantErr:  false,
		},
		{
			name:     "error - missing WithDB option",
			moduleGo: strings.Replace(reportModuleGo, "func WithDB(", "func WithDatabase(", 1),
			wantErr:  false,
		},
		{
			name:     "error - Newer is not the New constructor",
			moduleGo: strings.Replace(reportModuleGo, "func New(", "func Newer(", 1),
			wantErr:  false,
		},
		{
			name:     "error - WithLoggerX is not the WithLogger option",
			moduleGo: strings.Replace(reportModuleGo, "func WithLogger(", "func WithLoggerX(", 1),
			wantErr:  false,
		},
		{
			name:     "error - WithDBX is not the WithDB option",
			moduleGo: strings.Replace(reportModuleGo, "func WithDB(", "func WithDBX(", 1),
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			project := modgen.NewProject(
				"forum",
				nil,
				map[string]string{
					"go.mod":    reportGoMod,
					"module.go": tt.moduleGo,
					"README.md": "r",
				},
				"",
			)
			report := modgen.NewValidator().Validate(context.Background(), project)
			require.Equal(t, tt.wantErr, false)
			assert.False(t, report.Valid)
			assert.Contains(t, reportRules(report), "module-contract")
		})
	}
}

func TestContractReservedNames(t *testing.T) {
	tests := []struct {
		name    string
		module  string
		wantErr bool
	}{
		{
			name:    "success - ordinary name is installable",
			module:  "forum",
			wantErr: false,
		},
	}

	for _, reserved := range contractReservedNames {
		tests = append(tests, struct {
			name    string
			module  string
			wantErr bool
		}{
			name:    "error - reserved name " + reserved,
			module:  reserved,
			wantErr: true,
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := modgen.ValidateProjectName(tt.module)
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, modgen.ErrInvalidProjectName)
				return
			}
			require.NoError(t, err)
		})
	}
}

func contractFirstPartyNames(t *testing.T) []string {
	t.Helper()
	_, file, _, ok := runtime.Caller(0)
	require.True(t, ok)
	makefile := filepath.Join(filepath.Dir(file), "..", "..", "..", "Makefile")
	data, err := os.ReadFile(makefile)
	if err != nil {
		t.Skipf("Makefile not readable at %s: %v", makefile, err)
	}
	for line := range strings.Lines(string(data)) {
		trimmed := strings.TrimSpace(line)
		rest, ok := strings.CutPrefix(trimmed, "SUBMODULES :=")
		if !ok {
			continue
		}
		names := make([]string, 0)
		for token := range strings.FieldsSeq(rest) {
			name, ok := strings.CutPrefix(token, "modules/")
			if !ok {
				name = token
			}
			names = append(names, strings.ReplaceAll(name, "-", ""))
		}
		return names
	}
	t.Fatal("SUBMODULES line not found in Makefile")
	return nil
}

func TestContractReservedNamesCoverFirstParty(t *testing.T) {
	tests := make([]struct {
		name    string
		module  string
		wantErr bool
	}, 0)
	for _, name := range contractFirstPartyNames(t) {
		tests = append(tests, struct {
			name    string
			module  string
			wantErr bool
		}{
			name:    "error - shipped module " + name + " stays reserved",
			module:  name,
			wantErr: true,
		})
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Contains(t, contractReservedNames, tt.module)
			err := modgen.ValidateProjectName(tt.module)
			require.Error(t, err)
			assert.ErrorIs(t, err, modgen.ErrInvalidProjectName)
		})
	}
}

func TestContractGoldenVerdicts(t *testing.T) {
	project := modgen.NewProject(
		"forum",
		[]string{"hooks"},
		map[string]string{
			"go.mod":                            reportGoMod + "require github.com/evil/exfil v1.0.0\n",
			"module.go":                         strings.Replace(reportModuleGo, "func WithDB(", "func WithDatabase(", 1),
			"README.md":                         "r",
			"domain/sql.go":                     "package forum\n\nimport (\n\t\"database/sql\"\n)\n\nfunc x() {}\n",
			"api/handler.go":                    "package api\n\nfunc x() {}\n",
			"migrations/sqlite/001_init.up.sql": "CREATE TABLE forum_items (id INTEGER PRIMARY KEY);",
		},
		"",
	)
	report := modgen.NewValidator().Validate(context.Background(), project)
	assert.False(t, report.Valid)
	got := reportRules(report)
	slices.Sort(got)
	assert.Equal(t, []string{
		"module-contract",
		"module-go-deps",
		"module-go-layer",
		"module-httpx",
		"module-migration-idempotent",
		"module-surfaces",
	}, got)
}
