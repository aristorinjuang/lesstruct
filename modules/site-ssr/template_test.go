package sitessr_test

import (
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/modules/site-ssr"
	themedefault "github.com/aristorinjuang/lesstruct/modules/theme-default"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewTemplates(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)
	require.NotNil(t, templates)
}

func TestRenderIndex(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.IndexData{
		LayoutData: sitessr.LayoutData{
			Title:     "Test Site",
			PageTitle: "Test Site",
			Lang:      "en",
		},
		Posts: []sitessr.PostItem{
			{
				Slug:  "hello-world",
				Title: "Hello World",
			},
		},
	}

	renderErr := templates.RenderIndex(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "<html")
	assert.Contains(t, body, "Hello World")
	assert.Contains(t, body, `href="/hello-world"`)
	assert.Contains(t, body, "<style>")
	assert.Contains(t, body, "--color-bg")
	assert.NotContains(t, body, `rel="stylesheet" href="/static/`)
	assert.Contains(t, body, `<link rel="preload" as="font" type="font/woff2" crossorigin href="/static/inter-latin-var.woff2">`)
	assert.NotContains(t, body, "fonts.googleapis.com")
}

func TestRenderIndex_PostItemTagsAccepted(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.IndexData{
		LayoutData: sitessr.LayoutData{
			Title:     "Test Site",
			PageTitle: "Test Site",
			Lang:      "en",
		},
		Posts: []sitessr.PostItem{
			{
				Slug:  "hello-world",
				Title: "Hello World",
				Tags:  []string{"go", "tutorial"},
			},
		},
	}

	renderErr := templates.RenderIndex(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "Hello World")
	assert.Contains(t, body, `href="/hello-world"`)
}

func TestRenderIndex_Empty(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.IndexData{
		LayoutData: sitessr.LayoutData{
			Title:     "Empty Site",
			PageTitle: "Empty Site",
			Lang:      "en",
		},
		Posts: []sitessr.PostItem{},
	}

	renderErr := templates.RenderIndex(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "ui.no_posts")
}

func TestRenderContent(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.ContentData{
		LayoutData: sitessr.LayoutData{
			Title:     "My Post",
			PageTitle: "My Post - Test Site",
			OGTitle:   "My Post",
			OGDesc:    "A test post",
			Lang:      "en",
		},
		Slug:      "my-post",
		Body:      "<p>Hello <strong>world</strong></p>",
		Author:    "Admin",
		Username:  "admin",
		CreatedAt: time.Date(2025, 1, 1, 0, 0, 0, 0, time.UTC),
		Tags:      []string{"go", "test"},
	}

	renderErr := templates.RenderContent(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "My Post")
	assert.Contains(t, body, "<p>Hello <strong>world</strong></p>")
	assert.Contains(t, body, "go")
	assert.Contains(t, body, "test")
	assert.Contains(t, body, `href="/authors/admin"`)
	assert.Contains(t, body, "ui.back_to_home")
}

func TestRenderAuthor(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.AuthorData{
		LayoutData: sitessr.LayoutData{
			Title:     "Admin",
			PageTitle: "Admin - Test Site",
			Lang:      "en",
		},
		AuthorName: "Admin",
		Username:   "admin",
		Posts: []sitessr.PostItem{
			{Slug: "post-1", Title: "Post One"},
			{Slug: "post-2", Title: "Post Two"},
		},
	}

	renderErr := templates.RenderAuthor(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "Admin")
	assert.Contains(t, body, "Post One")
	assert.Contains(t, body, "Post Two")
}

func TestRenderNotFound(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.NotFoundData{
		LayoutData: sitessr.LayoutData{
			Title:     "Not Found",
			PageTitle: "Not Found - Test Site",
			Lang:      "en",
		},
	}

	renderErr := templates.RenderNotFound(w, data)
	require.NoError(t, renderErr)

	assert.Equal(t, http.StatusNotFound, w.Code)
	assert.Contains(t, w.Body.String(), "ui.not_found_404")
	assert.Contains(t, w.Body.String(), "ui.page_not_found")
}

func TestStaticFiles(t *testing.T) {
	handler := sitessr.StaticFiles(nil)
	require.NotNil(t, handler)

	req := httptest.NewRequest(http.MethodGet, "/style.css", nil)
	w := httptest.NewRecorder()
	handler.ServeHTTP(w, req)

	assert.Equal(t, http.StatusOK, w.Code)
	assert.Contains(t, w.Header().Get("Content-Type"), "text/css")
}

func TestNilEmbeddedFS_Degrades(t *testing.T) {
	// A misordered install (embedded artifact never set) must degrade, not
	// panic: this is the regression test for the default-theme boot SIGSEGV.
	sitessr.SetEmbeddedFS(nil)
	t.Cleanup(func() { sitessr.SetEmbeddedFS(themedefault.Files()) })

	tests := []struct {
		name string
		call func(t *testing.T)
	}{
		{
			name: "ReadThemeStyles returns empties",
			call: func(t *testing.T) {
				base, style := sitessr.ReadThemeStyles(nil)
				assert.Empty(t, base)
				assert.Empty(t, style)
			},
		},
		{
			name: "ComputeAssetHash returns dev",
			call: func(t *testing.T) {
				assert.Equal(t, "dev", sitessr.ComputeAssetHash(nil))
			},
		},
		{
			name: "EmbeddedStaticFS returns nil",
			call: func(t *testing.T) {
				assert.Nil(t, sitessr.EmbeddedStaticFS())
			},
		},
		{
			name: "StaticFiles serves 404",
			call: func(t *testing.T) {
				handler := sitessr.StaticFiles(nil)
				req := httptest.NewRequest(http.MethodGet, "/style.css", nil)
				w := httptest.NewRecorder()
				handler.ServeHTTP(w, req)
				assert.Equal(t, http.StatusNotFound, w.Code)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.NotPanics(t, func() { tt.call(t) })
		})
	}
}

func TestRenderVerifyEmail(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.VerifyEmailData{
		LayoutData: sitessr.LayoutData{
			Title:     "Verify Email",
			PageTitle: "Verify Email - Lesstruct",
			Lang:      "en",
		},
	}

	renderErr := templates.RenderVerifyEmail(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "ui.verify_email_title")
	assert.Contains(t, body, "auth-error")
	assert.Contains(t, body, "auth-success")
	assert.Contains(t, body, "/static/verify-email.js")
	assert.Contains(t, body, `href="/login"`)
	assert.Contains(t, body, `style="display:none"`)
}

func TestRenderResetPassword(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.ResetPasswordData{
		LayoutData: sitessr.LayoutData{
			Title:     "Reset Password",
			PageTitle: "Reset Password - Lesstruct",
			Lang:      "en",
		},
	}

	renderErr := templates.RenderResetPassword(w, data)
	require.NoError(t, renderErr)

	body := w.Body.String()
	assert.Contains(t, body, "ui.reset_password")
	assert.Contains(t, body, "ui.new_password")
	assert.Contains(t, body, "auth-error")
	assert.Contains(t, body, "auth-success")
	assert.Contains(t, body, "reset-form")
	assert.Contains(t, body, "new-password")
	assert.Contains(t, body, `autocomplete="new-password"`)
	assert.Contains(t, body, "/static/reset-password.js")
	assert.Contains(t, body, `href="/login"`)
	assert.Contains(t, body, `style="display:none"`)
}

func TestInlineStyles_ThemeCSSInlined(t *testing.T) {
	templates, err := sitessr.NewTemplates(nil, nil)
	require.NoError(t, err)

	w := httptest.NewRecorder()
	data := sitessr.IndexData{
		LayoutData: sitessr.LayoutData{
			Title:     "Test Site",
			PageTitle: "Test Site",
			Lang:      "en",
		},
	}
	require.NoError(t, templates.RenderIndex(w, data))

	body := w.Body.String()
	assert.Contains(t, body, "<style>")
	assert.Contains(t, body, "--color-bg")
	assert.NotContains(t, body, `rel="stylesheet" href="/static/`)
	assert.Contains(t, body, `<link rel="preload" as="font" type="font/woff2" crossorigin href="/static/inter-latin-var.woff2">`)
	assert.NotContains(t, body, "fonts.googleapis.com")
}

func TestRenderContent_PostTypeDispatch(t *testing.T) {
	tests := []struct {
		name         string
		postType     string
		postTypes    []string
		setupTheme   func(t *testing.T) *sitessr.Theme
		wantInOutput string
	}{
		{
			name:         "empty post type falls back to default",
			postType:     "",
			postTypes:    []string{"post"},
			setupTheme:   func(t *testing.T) *sitessr.Theme { return nil },
			wantInOutput: "content-article",
		},
		{
			name:         "unknown post type falls back to default",
			postType:     "menu-item",
			postTypes:    []string{"post", "page"},
			setupTheme:   func(t *testing.T) *sitessr.Theme { return nil },
			wantInOutput: "content-article",
		},
		{
			name:         "registered post type uses default when no theme override",
			postType:     "page",
			postTypes:    []string{"post", "page"},
			setupTheme:   func(t *testing.T) *sitessr.Theme { return nil },
			wantInOutput: "content-article",
		},
		{
			name:      "theme page.html overrides page post type",
			postType:  "page",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				pageHTML := `{{define "body"}}<div class="page-only">PAGE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page.html"), []byte(pageHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "PAGE TEMPLATE",
		},
		{
			name:      "theme page.html does not affect post rendering",
			postType:  "post",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				pageHTML := `{{define "body"}}<div class="page-only">PAGE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page.html"), []byte(pageHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "theme post.html overrides all types without specific override",
			postType:  "menu-item",
			postTypes: []string{"post", "page", "menu-item"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				postHTML := `{{define "body"}}<div class="custom-post">CUSTOM POST</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "post.html"), []byte(postHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "CUSTOM POST",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			theme := tt.setupTheme(t)
			templates, err := sitessr.NewTemplates(nil, nil, tt.postTypes...)
			require.NoError(t, err)

			w := httptest.NewRecorder()
			data := sitessr.ContentData{
				LayoutData: sitessr.LayoutData{
					Title:     "Test",
					PageTitle: "Test",
					Lang:      "en",
				},
				Slug:     "test",
				Body:     "<p>Body</p>",
				PostType: tt.postType,
			}

			if theme != nil {
				templates, err = sitessr.NewTemplates(theme, nil, tt.postTypes...)
				require.NoError(t, err)
			}

			require.NoError(t, templates.RenderContent(w, data))
			assert.Contains(t, w.Body.String(), tt.wantInOutput)
		})
	}
}

func TestRenderContent_PerSlugOverride(t *testing.T) {
	tests := []struct {
		name         string
		postType     string
		slug         string
		postTypes    []string
		setupTheme   func(t *testing.T) *sitessr.Theme
		wantInOutput string
	}{
		{
			name:      "per-slug template applies when post type and slug match",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div class="page-about">ABOUT SLUG TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page-about.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "ABOUT SLUG TEMPLATE",
		},
		{
			name:      "per-slug template does not apply when slug differs",
			postType:  "page",
			slug:      "contact",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div class="page-about">ABOUT SLUG TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page-about.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "per-slug template does not apply when post type differs",
			postType:  "post",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div class="page-about">ABOUT SLUG TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page-about.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "falls through to per-post-type template when per-slug file missing",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				pageHTML := `{{define "body"}}<div class="page-only">PAGE POST-TYPE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page.html"), []byte(pageHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "PAGE POST-TYPE TEMPLATE",
		},
		{
			name:      "falls through to default when neither per-slug nor per-post-type present",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "per-slug template with hyphenated slug (page-about-us.html)",
			postType:  "page",
			slug:      "about-us",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div class="page-about-us">HYHENATED SLUG TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page-about-us.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "HYHENATED SLUG TEMPLATE",
		},
		{
			name:      "per-slug template with hyphenated post type (menu-item-special.html)",
			postType:  "menu-item",
			slug:      "special",
			postTypes: []string{"post", "page", "menu-item"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div class="menu-item-special">HYPHENATED TYPE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "menu-item-special.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "HYPHENATED TYPE TEMPLATE",
		},
		{
			name:      "longest post-type prefix wins when both menu and menu-item are registered",
			postType:  "menu-item",
			slug:      "special",
			postTypes: []string{"post", "page", "menu", "menu-item"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				shortMatch := `{{define "body"}}<div>SHORT MATCH (menu, item-special)</div>{{end}}`
				longMatch := `{{define "body"}}<div>LONG MATCH (menu-item, special)</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "menu-item-special.html"), []byte(longMatch), 0644))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "menu-item.html"), []byte(shortMatch), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "LONG MATCH (menu-item, special)",
		},
		{
			name:      "per-post-type template file is not mistaken for per-slug override",
			postType:  "page",
			slug:      "page",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				pageHTML := `{{define "body"}}<div class="page-post-type">PAGE POST-TYPE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page.html"), []byte(pageHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "PAGE POST-TYPE TEMPLATE",
		},
		{
			name:      "unknown post-type prefix is ignored (random-foo.html)",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				content := `{{define "body"}}<div>UNKNOWN TYPE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "random-foo.html"), []byte(content), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "nil theme skips per-slug scan entirely",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			wantInOutput: "content-article",
		},
		{
			name:      "empty theme dir skips per-slug scan entirely",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				return &sitessr.Theme{Dir: ""}
			},
			wantInOutput: "content-article",
		},
		{
			name:      "per-slug takes precedence over per-post-type when both exist",
			postType:  "page",
			slug:      "about",
			postTypes: []string{"post", "page"},
			setupTheme: func(t *testing.T) *sitessr.Theme {
				dir := t.TempDir()
				require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0755))
				pageHTML := `{{define "body"}}<div>PAGE POST-TYPE TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page.html"), []byte(pageHTML), 0644))
				slugHTML := `{{define "body"}}<div>PAGE-SPECIFIC SLUG TEMPLATE</div>{{end}}`
				require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "page-about.html"), []byte(slugHTML), 0644))
				return &sitessr.Theme{Dir: dir}
			},
			wantInOutput: "PAGE-SPECIFIC SLUG TEMPLATE",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			theme := tt.setupTheme(t)
			templates, err := sitessr.NewTemplates(theme, nil, tt.postTypes...)
			require.NoError(t, err)

			w := httptest.NewRecorder()
			data := sitessr.ContentData{
				LayoutData: sitessr.LayoutData{
					Title:     "Test",
					PageTitle: "Test",
					Lang:      "en",
				},
				Slug:     tt.slug,
				Body:     "<p>Body</p>",
				PostType: tt.postType,
			}

			require.NoError(t, templates.RenderContent(w, data))
			assert.Contains(t, w.Body.String(), tt.wantInOutput)
		})
	}
}

func TestRenderLayoutScriptsIntact(t *testing.T) {
	tests := []struct {
		name   string
		render func(templates *sitessr.Templates, w *httptest.ResponseRecorder) error
	}{
		{
			name: "success - index keeps script includes intact",
			render: func(templates *sitessr.Templates, w *httptest.ResponseRecorder) error {
				return templates.RenderIndex(w, sitessr.IndexData{
					LayoutData: sitessr.LayoutData{
						Title:     "Test Site",
						PageTitle: "Test Site",
						Lang:      "en",
					},
				})
			},
		},
		{
			name: "success - not found keeps script includes intact",
			render: func(templates *sitessr.Templates, w *httptest.ResponseRecorder) error {
				return templates.RenderNotFound(w, sitessr.NotFoundData{
					LayoutData: sitessr.LayoutData{
						Title:     "Not Found",
						PageTitle: "Not Found - Test Site",
						Lang:      "en",
					},
				})
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			templates, err := sitessr.NewTemplates(nil, nil)
			require.NoError(t, err)
			w := httptest.NewRecorder()
			require.NoError(t, tt.render(templates, w))
			body := w.Body.String()
			assert.Contains(t, body, `<script src="/static/nav-auth.js" defer></script>`)
			assert.Contains(t, body, `<script src="/static/search.js" defer></script>`)
			assert.NotContains(t, body, `\x3Cscript`)
			assert.NotContains(t, body, `\x3cscript`)
		})
	}
}

func TestStaticFilesThemedTTL(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T) *sitessr.Theme
		path    string
		wantTTL string
	}{
		{
			name: "success - themed css uses short ttl",
			setup: func(t *testing.T) *sitessr.Theme {
				return &sitessr.Theme{Dir: t.TempDir()}
			},
			path:    "/style.css",
			wantTTL: "public, max-age=300",
		},
		{
			name: "success - themed js uses short ttl",
			setup: func(t *testing.T) *sitessr.Theme {
				return &sitessr.Theme{Dir: t.TempDir()}
			},
			path:    "/nav-auth.js",
			wantTTL: "public, max-age=300",
		},
		{
			name: "success - embedded css keeps day ttl",
			setup: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			path:    "/style.css",
			wantTTL: "public, max-age=86400",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := sitessr.StaticFiles(tt.setup(t))
			req := httptest.NewRequest(http.MethodGet, tt.path, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tt.wantTTL, w.Header().Get("Cache-Control"))
		})
	}
}

func TestStaticFilesReloadTTL(t *testing.T) {
	tests := []struct {
		name    string
		initial func(t *testing.T) *sitessr.Theme
		reload  func(t *testing.T) *sitessr.Theme
		wantTTL string
	}{
		{
			name: "success - reload to themed shortens ttl",
			initial: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			reload: func(t *testing.T) *sitessr.Theme {
				return &sitessr.Theme{Dir: t.TempDir()}
			},
			wantTTL: "public, max-age=300",
		},
		{
			name: "success - reload to embedded restores day ttl",
			initial: func(t *testing.T) *sitessr.Theme {
				return &sitessr.Theme{Dir: t.TempDir()}
			},
			reload: func(t *testing.T) *sitessr.Theme {
				return nil
			},
			wantTTL: "public, max-age=86400",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := sitessr.StaticFiles(tt.initial(t))
			handler.Reload(tt.reload(t))
			req := httptest.NewRequest(http.MethodGet, "/style.css", nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tt.wantTTL, w.Header().Get("Cache-Control"))
		})
	}
}

func TestStaticFilesPinnedContentTypes(t *testing.T) {
	tests := []struct {
		name                string
		filename            string
		content             string
		wantContentType     string
		wantBody            string
		wantDispositionPart string
	}{
		{
			name:            "success - font html is pinned to font type",
			filename:        "x.woff2",
			content:         `<script>alert(1)</script>`,
			wantContentType: "font/woff2",
			wantBody:        `<script>alert(1)</script>`,
		},
		{
			name:            "success - uppercase font extension is pinned",
			filename:        "y.WOFF2",
			content:         `<script>alert(1)</script>`,
			wantContentType: "font/woff2",
			wantBody:        `<script>alert(1)</script>`,
		},
		{
			name:                "success - unknown extension downloads",
			filename:            "data.blah",
			content:             `<script>alert(1)</script>`,
			wantContentType:     "application/octet-stream",
			wantBody:            `<script>alert(1)</script>`,
			wantDispositionPart: `attachment; filename="data.blah"`,
		},
		{
			name:            "success - svg keeps image type",
			filename:        "logo.svg",
			content:         `<svg onload="alert(1)"></svg>`,
			wantContentType: "image/svg+xml",
			wantBody:        `<svg onload="alert(1)"></svg>`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "static"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "static", tt.filename), []byte(tt.content), 0o644))
			handler := sitessr.StaticFiles(&sitessr.Theme{Dir: dir})
			req := httptest.NewRequest(http.MethodGet, "/"+tt.filename, nil)
			w := httptest.NewRecorder()
			handler.ServeHTTP(w, req)
			require.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tt.wantContentType, w.Header().Get("Content-Type"))
			assert.Equal(t, tt.wantBody, w.Body.String())
			if tt.wantDispositionPart != "" {
				assert.Equal(t, tt.wantDispositionPart, w.Header().Get("Content-Disposition"))
			} else {
				assert.Empty(t, w.Header().Get("Content-Disposition"))
			}
		})
	}
}
