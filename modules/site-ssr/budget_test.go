package sitessr_test

import (
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	sitessr "github.com/aristorinjuang/lesstruct/modules/site-ssr"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// nestRanges builds a homepage body with depth nested range blocks over the
// site posts and x at the center: the PT-002 shape at any depth.
func nestRanges(depth int) string {
	var sb strings.Builder
	sb.WriteString(`{{define "body"}}`)
	for range depth {
		sb.WriteString(`{{range $.Posts}}`)
	}
	sb.WriteString(`x`)
	for range depth {
		sb.WriteString(`{{end}}`)
	}
	sb.WriteString(`{{end}}`)
	return sb.String()
}

func TestRenderBudget(t *testing.T) {
	tightSteps := sitessr.NewRenderBudget(1000, 8<<20, 5*time.Second)
	tightBytes := sitessr.NewRenderBudget(5000000, 10, 5*time.Second)
	instantTimeout := sitessr.NewRenderBudget(5000000, 8<<20, time.Nanosecond)
	disabled := sitessr.NewRenderBudget(0, 0, 0)

	tests := []struct {
		name       string
		homepage   string
		posts      int
		pageBudget *sitessr.RenderBudget
		wantErr    bool
		wantBudget bool
	}{
		{
			name:       "success - normal render within defaults",
			homepage:   `{{define "body"}}<ul>{{range .Posts}}<li>{{.Title}}</li>{{end}}</ul>{{end}}`,
			posts:      2,
			pageBudget: nil,
			wantErr:    false,
			wantBudget: false,
		},
		{
			name:       "error - deep nesting refused at load",
			homepage:   nestRanges(26),
			posts:      2,
			pageBudget: nil,
			wantErr:    true,
			wantBudget: true,
		},
		{
			name:       "error - step budget aborts fan-out",
			homepage:   nestRanges(3),
			posts:      30,
			pageBudget: &tightSteps,
			wantErr:    true,
			wantBudget: true,
		},
		{
			name:       "error - output bytes capped",
			homepage:   `{{define "body"}}<ul>{{range .Posts}}<li>{{.Title}}</li>{{end}}</ul>{{end}}`,
			posts:      2,
			pageBudget: &tightBytes,
			wantErr:    true,
			wantBudget: true,
		},
		{
			name:       "error - instant timeout aborts render",
			homepage:   `{{define "body"}}<ul>{{range .Posts}}<li>{{.Title}}</li>{{end}}</ul>{{end}}`,
			posts:      2,
			pageBudget: &instantTimeout,
			wantErr:    true,
			wantBudget: true,
		},
		{
			name:       "success - zero budget disables enforcement",
			homepage:   `{{define "body"}}<ul>{{range .Posts}}<li>{{.Title}}</li>{{end}}</ul>{{end}}`,
			posts:      2,
			pageBudget: &disabled,
			wantErr:    false,
			wantBudget: false,
		},
		{
			name:       "success - depth ten renders within defaults",
			homepage:   nestRanges(10),
			posts:      2,
			pageBudget: nil,
			wantErr:    false,
			wantBudget: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.pageBudget != nil {
				old := sitessr.PageBudget
				sitessr.PageBudget = *tt.pageBudget
				defer func() { sitessr.PageBudget = old }()
			}
			dir := t.TempDir()
			require.NoError(t, os.MkdirAll(filepath.Join(dir, "templates"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "templates", "homepage.html"), []byte(tt.homepage), 0o644))
			templates, err := sitessr.NewTemplates(&sitessr.Theme{Dir: dir}, nil)
			if err != nil {
				if tt.wantErr {
					if tt.wantBudget {
						assert.True(t, sitessr.IsBudgetExceeded(err), "expected budget error, got %v", err)
					}
					return
				}
				require.NoError(t, err)
				return
			}
			posts := make([]sitessr.PostItem, 0, tt.posts)
			for range tt.posts {
				posts = append(posts, sitessr.PostItem{
					Slug:  "post",
					Title: "Post",
				})
			}
			data := sitessr.IndexData{
				LayoutData: sitessr.LayoutData{
					Title:     "Test Site",
					PageTitle: "Test Site",
					Lang:      "en",
				},
				Posts: posts,
			}
			w := httptest.NewRecorder()
			err = templates.RenderHome(w, data)
			if tt.wantErr {
				require.Error(t, err)
				if tt.wantBudget {
					assert.True(t, sitessr.IsBudgetExceeded(err), "expected budget error, got %v", err)
				}
				return
			}
			require.NoError(t, err)
		})
	}
}
