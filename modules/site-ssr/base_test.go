package sitessr_test

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/aristorinjuang/lesstruct/modules/site-ssr"
	themedefault "github.com/aristorinjuang/lesstruct/modules/theme-default"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestBaseThemeWithBase(t *testing.T) {
	tests := []struct {
		name      string
		setupBase func(t *testing.T) *sitessr.BaseTheme
		setupThem func(t *testing.T) *sitessr.Theme
		check     func(t *testing.T, theme *sitessr.Theme, base *sitessr.BaseTheme)
	}{
		{
			name: "success - explicit base supplies styles without globals",
			setupBase: func(t *testing.T) *sitessr.BaseTheme {
				files := fstest.MapFS{
					"static/base.css":     &fstest.MapFile{Data: []byte(":root{--from-base:1}")},
					"static/style.css":    &fstest.MapFile{Data: []byte(".btn{color:red}")},
					"pages/layout.gohtml": &fstest.MapFile{Data: []byte(`{{define "layout"}}<html><head>{{inlineStyles}}</head><body>{{template "body" .}}</body></html>{{end}}`)},
					"pages/index.gohtml":  &fstest.MapFile{Data: []byte(`{{define "body"}}<main>Hi</main>{{end}}`)},
				}
				base := sitessr.NewBaseTheme(files, nil, nil)
				return &base
			},
			setupThem: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			check: func(t *testing.T, theme *sitessr.Theme, base *sitessr.BaseTheme) {
				baseCSS, styleCSS := sitessr.ReadThemeStylesWithBase(theme, base)
				assert.Contains(t, baseCSS, "--from-base")
				assert.Contains(t, styleCSS, ".btn")
				assert.NotEqual(t, "dev", sitessr.ComputeAssetHashWithBase(theme, base))
			},
		},
		{
			name: "success - theme override wins over explicit base",
			setupBase: func(t *testing.T) *sitessr.BaseTheme {
				files := fstest.MapFS{
					"static/base.css":  &fstest.MapFile{Data: []byte(":root{--from-base:1}")},
					"static/style.css": &fstest.MapFile{Data: []byte(".btn{color:base}")},
				}
				base := sitessr.NewBaseTheme(files, nil, nil)
				return &base
			},
			setupThem: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "static"), 0755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "static", "style.css"), []byte(".btn{color:override}"), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			check: func(t *testing.T, theme *sitessr.Theme, base *sitessr.BaseTheme) {
				baseCSS, styleCSS := sitessr.ReadThemeStylesWithBase(theme, base)
				assert.Contains(t, baseCSS, "--from-base")
				assert.Contains(t, styleCSS, "override")
				assert.NotContains(t, styleCSS, "color:base")
			},
		},
		{
			name: "success - nil base falls back to globals",
			setupBase: func(t *testing.T) *sitessr.BaseTheme {
				return nil
			},
			setupThem: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			check: func(t *testing.T, theme *sitessr.Theme, base *sitessr.BaseTheme) {
				baseCSS, _ := sitessr.ReadThemeStylesWithBase(theme, base)
				assert.NotEmpty(t, baseCSS)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			base := tt.setupBase(t)
			theme := tt.setupThem(t)
			tt.check(t, theme, base)
		})
	}
}

func TestWithBaseEntryPoints(t *testing.T) {
	tests := []struct {
		name  string
		check func(t *testing.T)
	}{
		{
			name: "success - static files serve explicit base",
			check: func(t *testing.T) {
				files := fstest.MapFS{
					"static/base.css": &fstest.MapFile{Data: []byte(":root{}")},
				}
				base := sitessr.NewBaseTheme(files, nil, nil)
				handler := sitessr.StaticFilesWithBase(nil, &base)
				require.NotNil(t, handler)
				handler.ReloadWithBase(nil, &base)
			},
		},
		{
			name: "success - embedded static fs returns base subtree",
			check: func(t *testing.T) {
				files := fstest.MapFS{
					"static/base.css": &fstest.MapFile{Data: []byte(":root{}")},
				}
				base := sitessr.NewBaseTheme(files, nil, nil)
				fsys := sitessr.EmbeddedStaticFSWithBase(&base)
				require.NotNil(t, fsys)
			},
		},
		{
			name: "success - reload from disk with explicit base",
			check: func(t *testing.T) {
				files := fstest.MapFS{
					"pages/layout.gohtml": &fstest.MapFile{Data: []byte(fixtureLayout)},
					"pages/index.gohtml":  &fstest.MapFile{Data: []byte(fixtureBody)},
				}
				base := sitessr.NewBaseTheme(files, nil, nil)
				templates, err := sitessr.NewTemplatesWithBase(nil, &base, nil)
				require.NoError(t, err)
				require.NoError(t, templates.ReloadFromDiskWithBase(nil, &base))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.check(t)
		})
	}
}

func TestInlineStylesEscapesStyleClose(t *testing.T) {
	tests := []struct {
		name     string
		styleCSS string
		baseCSS  string
		wantEsc  string
		wantRaw  string
	}{
		{
			name:     "success - hostile sheet is escaped",
			styleCSS: "a{color:red}</style><script>alert(1)</script>",
			baseCSS:  ":root{}",
			wantEsc:  `<\/style>`,
			wantRaw:  "</style><script>",
		},
		{
			name:     "success - uppercase close is escaped",
			styleCSS: "a{}</STYLE>",
			baseCSS:  ":root{}",
			wantEsc:  `<\/`,
			wantRaw:  "",
		},
		{
			name:     "success - short sheet passes through",
			styleCSS: "</sty",
			baseCSS:  ":root{}",
			wantEsc:  "<style>",
			wantRaw:  "",
		},
		{
			name:     "success - mixed case is escaped",
			styleCSS: "a{}</sTyLe>",
			baseCSS:  ":root{}",
			wantEsc:  `<\/sTyLe>`,
			wantRaw:  "",
		},
		{
			name:     "success - longer tag escapes opener only",
			styleCSS: "a{}x</stylesetter>",
			baseCSS:  ":root{}",
			wantEsc:  `<\/style`,
			wantRaw:  "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "static"), 0755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "static", "base.css"), []byte(tt.baseCSS), 0644))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "static", "style.css"), []byte(tt.styleCSS), 0644))
			theme := &sitessr.Theme{Dir: dir}
			base := sitessr.NewBaseTheme(themedefault.Files(), nil, nil)
			templates, err := sitessr.NewTemplatesWithBase(theme, &base, nil)
			require.NoError(t, err)
			w := httptest.NewRecorder()
			require.NoError(t, templates.RenderIndex(w, sitessr.IndexData{
				LayoutData: sitessr.LayoutData{Title: "Test", PageTitle: "Test", Lang: "en"},
			}))
			body := w.Body.String()
			assert.Contains(t, body, tt.wantEsc)
			if tt.wantRaw != "" {
				assert.NotContains(t, body, tt.wantRaw)
			}
		})
	}
}

func TestNewTemplatesWithBaseStandalone(t *testing.T) {
	tests := []struct {
		name     string
		pages    []string
		wantPage bool
	}{
		{
			name:     "success - explicit pages render without globals",
			pages:    []string{"cart"},
			wantPage: true,
		},
		{
			name:     "success - no pages means no standalone",
			pages:    nil,
			wantPage: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			files := fstest.MapFS{
				"pages/layout.gohtml":          {Data: []byte(fixtureLayout)},
				"pages/index.gohtml":           {Data: []byte(fixtureBody)},
				"pages/homepage.gohtml":        {Data: []byte(fixtureBody)},
				"pages/author.gohtml":          {Data: []byte(fixtureBody)},
				"pages/tag.gohtml":             {Data: []byte(fixtureBody)},
				"pages/not_found.gohtml":       {Data: []byte(fixtureBody)},
				"pages/login.gohtml":           {Data: []byte(fixtureBody)},
				"pages/register.gohtml":        {Data: []byte(fixtureBody)},
				"pages/forgot_password.gohtml": {Data: []byte(fixtureBody)},
				"pages/verify_email.gohtml":    {Data: []byte(fixtureBody)},
				"pages/reset_password.gohtml":  {Data: []byte(fixtureBody)},
				"pages/post.gohtml":            {Data: []byte(fixtureBody)},
				"pages/cart.gohtml":            {Data: []byte(fixtureCartBody)},
			}
			base := sitessr.NewBaseTheme(files, map[string]any{"shout": strings.ToUpper}, tt.pages)
			templates, err := sitessr.NewTemplatesWithBase(nil, &base, nil)
			require.NoError(t, err)
			assert.Equal(t, tt.wantPage, templates.HasPage("cart"))
		})
	}
}
