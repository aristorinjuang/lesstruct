package themegen_test

import (
	"context"
	"testing"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStrictValidator(t *testing.T) {
	tests := []struct {
		name      string
		theme     themegendomain.Theme
		wantValid bool
		wantRule  string
	}{
		{
			name: "success - clean theme",
			theme: themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
				"static/base.css": ":root{}",
			}, ""),
			wantValid: true,
		},
		{
			name: "error - style close tag",
			theme: themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": "a{}</style>",
			}, ""),
			wantValid: false,
			wantRule:  "css-style-close",
		},
		{
			name: "error - inline handler without space",
			theme: themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<svg/onload=alert(1)>`,
			}, ""),
			wantValid: false,
			wantRule:  "template-handler",
		},
		{
			name: "error - script element",
			theme: themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `<script>alert(1)</script>`,
			}, ""),
			wantValid: false,
			wantRule:  "template-script",
		},
		{
			name: "error - root file",
			theme: themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
				"static/base.css": ":root{}",
				"root/sw.js":      "x",
			}, ""),
			wantValid: false,
			wantRule:  "theme-root-file",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			validator := themegendomain.NewStrictValidator()
			report := validator.Validate(context.Background(), tt.theme)
			assert.Equal(t, tt.wantValid, report.Valid)
			if tt.wantRule != "" {
				found := false
				for _, finding := range report.Findings {
					if finding.Rule == tt.wantRule {
						found = true
						break
					}
				}
				assert.True(t, found, "expected rule %q", tt.wantRule)
			}
			if !tt.wantValid {
				require.NotEmpty(t, report.Findings)
			}
		})
	}
}

func TestServiceGenerateStrictNoDouble(t *testing.T) {
	tests := []struct {
		name          string
		files         map[string]string
		wantRule      string
		wantRuleCount int
	}{
		{
			name: "success - strict validator reports script once",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><script>alert(1)</script></main>{{end}}`,
			},
			wantRule:      "template-script",
			wantRuleCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := stubGeneration{
				theme: themegendomain.NewTheme("probe-theme", themegendomain.EditionBlog, tt.files, ""),
			}
			store := newStubStore()
			svc := themegendomain.NewService(gen, themegendomain.NewStrictValidator(), store, nil, themegendomain.EditionBlog)
			_, report, err := svc.Generate(context.Background(), themegendomain.NewBrief("A theme", "", false), themegendomain.EditionBlog)
			require.Error(t, err)
			count := 0
			for _, finding := range report.Findings {
				if finding.Rule == tt.wantRule {
					count++
				}
			}
			assert.Equal(t, tt.wantRuleCount, count)
		})
	}
}

type duplicateValidator struct {
	report themegendomain.ValidationReport
}

func (v duplicateValidator) Validate(_ context.Context, _ themegendomain.Theme) themegendomain.ValidationReport {
	return v.report
}

func TestServiceGenerateDedupesCustomValidator(t *testing.T) {
	tests := []struct {
		name          string
		files         map[string]string
		wantRuleCount int
	}{
		{
			name: "success - duplicate scan findings collapse to one",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><script>alert(1)</script></main>{{end}}`,
			},
			wantRuleCount: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			theme := themegendomain.NewTheme("probe-theme", themegendomain.EditionBlog, tt.files, "")
			prescanned := themegendomain.ScanGeneratedThemeFiles(tt.files)
			require.NotEmpty(t, prescanned)
			validator := duplicateValidator{
				report: themegendomain.NewFindingsReport(prescanned),
			}
			gen := stubGeneration{theme: theme}
			store := newStubStore()
			svc := themegendomain.NewService(gen, validator, store, nil, themegendomain.EditionBlog)
			_, report, err := svc.Generate(context.Background(), themegendomain.NewBrief("A theme", "", false), themegendomain.EditionBlog)
			require.Error(t, err)
			count := 0
			for _, finding := range report.Findings {
				if finding.Rule == "template-script" {
					count++
				}
			}
			assert.Equal(t, tt.wantRuleCount, count)
		})
	}
}
