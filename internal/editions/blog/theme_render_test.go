package blog_test

import (
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
	themedefault "github.com/aristorinjuang/lesstruct/modules/theme-default"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func installDefaultTheme(t *testing.T) {
	t.Helper()

	module := themedefault.New()
	sitessr.SetEmbeddedFS(module.ThemeFiles())
	sitessr.SetThemeFuncs(module.ThemeFuncs())
	t.Cleanup(func() {
		sitessr.SetEmbeddedFS(nil)
		sitessr.SetThemeFuncs(nil)
		sitessr.SetThemePages(nil)
	})
}

func defaultLayout() sitessr.LayoutData {
	return sitessr.LayoutData{
		Title:       "Lesstruct",
		Description: "A Lesstruct blog.",
		OGTitle:     "Lesstruct",
		OGDesc:      "A Lesstruct blog.",
		PageTitle:   "Lesstruct",
		CurrentPath: "/",
		Lang:        "en",
		SiteConfig:  sitessr.SiteConfig{Name: "Lesstruct"},
		NavigationItems: []sitessr.NavigationItem{
			{Title: "Home", URL: "/", IsActive: true},
		},
	}
}

func defaultPost() sitessr.PostItem {
	return sitessr.PostItem{
		Slug:            "hello-world",
		Title:           "Hello World",
		MetaDescription: "First post.",
		CreatedAt:       time.Date(2026, 10, 21, 0, 0, 0, 0, time.UTC),
		Tags:            []string{"general"},
	}
}

func TestDefaultThemeRendersReactions(t *testing.T) {
	installDefaultTheme(t)

	templates, err := sitessr.NewTemplates(nil, nil, "post", "page")
	require.NoError(t, err)

	post := defaultPost()
	base := sitessr.ContentData{
		LayoutData: defaultLayout(),
		Slug:       post.Slug,
	}
	tests := []struct {
		name             string
		reactions        sitessr.ReactionData
		wantRail         bool
		wantClaps        int
		wantReadLaters   int
		wantCounts       int
		wantHiddenCounts int
	}{
		{
			name: "success - rail with zero count hidden",
			reactions: sitessr.ReactionData{
				Enabled:    true,
				Clap:       true,
				ReadLater:  true,
				ShowCounts: true,
				Claps:      0,
				Clappers:   0,
				MaxClaps:   20,
			},
			wantRail:         true,
			wantClaps:        2,
			wantReadLaters:   2,
			wantCounts:       2,
			wantHiddenCounts: 2,
		},
		{
			name: "success - rail with counts",
			reactions: sitessr.ReactionData{
				Enabled:    true,
				Clap:       true,
				ReadLater:  true,
				ShowCounts: true,
				Claps:      7,
				Clappers:   3,
				MaxClaps:   20,
			},
			wantRail:         true,
			wantClaps:        2,
			wantReadLaters:   2,
			wantCounts:       2,
			wantHiddenCounts: 0,
		},
		{
			name: "success - clap disabled hides clap instances",
			reactions: sitessr.ReactionData{
				Enabled:    true,
				Clap:       false,
				ReadLater:  true,
				ShowCounts: true,
				Claps:      0,
				Clappers:   0,
				MaxClaps:   20,
			},
			wantRail:         true,
			wantClaps:        0,
			wantReadLaters:   2,
			wantCounts:       0,
			wantHiddenCounts: 0,
		},
		{
			name: "success - read later disabled hides read later instances",
			reactions: sitessr.ReactionData{
				Enabled:    true,
				Clap:       true,
				ReadLater:  false,
				ShowCounts: true,
				Claps:      3,
				Clappers:   1,
				MaxClaps:   20,
			},
			wantRail:         true,
			wantClaps:        2,
			wantReadLaters:   0,
			wantCounts:       2,
			wantHiddenCounts: 0,
		},
		{
			name:             "success - disabled hides rail",
			reactions:        sitessr.ReactionData{},
			wantRail:         false,
			wantClaps:        0,
			wantReadLaters:   0,
			wantCounts:       0,
			wantHiddenCounts: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := base
			data.Reactions = tt.reactions
			w := httptest.NewRecorder()
			require.NoError(t, templates.RenderContent(w, data))

			body := w.Body.String()
			if !tt.wantRail {
				assert.NotContains(t, body, `id="reactions"`)
				assert.NotContains(t, body, `src="/static/reactions.js"`)
				return
			}
			assert.Contains(t, body, `id="reactions"`)
			assert.Contains(t, body, `class="reactions-rail"`)
			assert.Contains(t, body, `data-slug="`+post.Slug+`"`)
			assert.Contains(t, body, `data-max-claps="20"`)
			assert.Contains(t, body, `data-label-clap=`)
			assert.Contains(t, body, `data-label-read-later=`)
			assert.Contains(t, body, `data-label-remove-read-later=`)
			assert.Contains(t, body, `data-label-login=`)
			assert.Contains(t, body, `data-label-limit=`)
			assert.Equal(t, 1, strings.Count(body, `src="/static/reactions.js"`))
			if tt.wantClaps > 0 {
				assert.Contains(t, body, `viewBox="0 0 256 256"`)
			}
			assert.Equal(t, tt.wantClaps, strings.Count(body, `data-reaction="clap"`))
			assert.Equal(t, tt.wantReadLaters, strings.Count(body, `data-reaction="read-later"`))
			assert.Equal(t, tt.wantCounts, strings.Count(body, `data-reaction-count`))
			assert.Equal(t, tt.wantHiddenCounts, strings.Count(body, `data-reaction-count hidden`))
		})
	}
}
