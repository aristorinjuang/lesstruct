package themecheck_test

import (
	"context"
	"strings"
	"testing"

	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
	themedefault "github.com/aristorinjuang/lesstruct/modules/theme-default"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/pkg/themecheck"
	"github.com/stretchr/testify/assert"
)

func TestValidator(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantValid bool
		wantRule  string
	}{
		{
			name:      "success - stylesheet only skips gate",
			files:     map[string]string{"static/base.css": ":root{}"},
			wantValid: true,
		},
		{
			name: "success - valid template",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><h1>{{.Title}}</h1></main>{{end}}`,
			},
			wantValid: true,
		},
		{
			name: "error - unclosed template",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<div>unclosed`,
			},
			wantValid: false,
			wantRule:  "template-parse",
		},
		{
			name: "error - unknown field",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<p>{{.MissingField}}</p>{{end}}`,
			},
			wantValid: false,
			wantRule:  "template-render",
		},
		{
			name: "error - deeply nested ranges refuse in under a second",
			files: map[string]string{
				"static/base.css": ":root{}",
				"static/style.css": ".a{color:red}",
				"templates/homepage.html": `{{define "body"}}` +
					strings.Repeat(`{{range $.Posts}}`, 26) + `x` +
					strings.Repeat(`{{end}}`, 26) + `{{end}}`,
			},
			wantValid: false,
			wantRule:  "template-parse",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sitessr.SetEmbeddedFS(themedefault.Files())
			t.Cleanup(func() { sitessr.SetEmbeddedFS(nil) })
			validator := themecheck.NewValidator(nil, "post")
			theme := themegendomain.NewTheme("test-theme", themegendomain.EditionBlog, tt.files, "")
			report := validator.Validate(context.Background(), theme)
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
		})
	}
}

func TestValidatorWithBase(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantValid bool
	}{
		{
			name:      "success - explicit base validates without globals",
			files:     map[string]string{"static/base.css": ":root{}"},
			wantValid: true,
		},
		{
			name: "success - valid template with explicit base",
			files: map[string]string{
				"static/base.css":      ":root{}",
				"templates/index.html": `{{define "body"}}<main><h1>{{.Title}}</h1></main>{{end}}`,
			},
			wantValid: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := sitessr.NewBaseTheme(themedefault.Files(), themedefault.New().ThemeFuncs(), nil)
			validator := themecheck.NewValidatorWithBase(nil, &base, "post")
			theme := themegendomain.NewTheme("test-theme", themegendomain.EditionBlog, tt.files, "")
			report := validator.Validate(context.Background(), theme)
			assert.Equal(t, tt.wantValid, report.Valid)
		})
	}
}
