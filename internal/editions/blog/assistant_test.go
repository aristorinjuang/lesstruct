package blog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/internal/config"
	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	contentmocks "github.com/aristorinjuang/lesstruct/internal/domain/content/mocks"
	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	commentdomain "github.com/aristorinjuang/lesstruct/modules/comments/domain"
	commentmocks "github.com/aristorinjuang/lesstruct/modules/comments/domain/mocks"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	modgenmocks "github.com/aristorinjuang/lesstruct/modules/modgen/domain/mocks"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	plugingenmocks "github.com/aristorinjuang/lesstruct/modules/plugingen/domain/mocks"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	thememocks "github.com/aristorinjuang/lesstruct/modules/themegen/domain/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestAssistantContentPortCreateDraft(t *testing.T) {
	tests := []struct {
		name     string
		content  string
		wantErr  bool
		wantForm kernelcontent.Format
	}{
		{
			name:     "success - markdown text stored as markdown",
			content:  "Our spring range is here.",
			wantForm: kernelcontent.FormatMarkdown,
		},
		{
			name:     "success - html-ish text still stored as markdown",
			content:  "<p>Our spring range</p>",
			wantErr:  false,
			wantForm: kernelcontent.FormatMarkdown,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			repo.On("CheckSlugUnique", mock.Anything, mock.Anything, mock.Anything).Return(true, nil)
			var captured *kernelcontent.Content
			repo.On("Create", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				captured = args.Get(1).(*kernelcontent.Content)
			}).Return(nil)
			port := NewAssistantContentPort(contentservice.NewService(repo, nil, nil))

			info, err := port.CreateDraft(context.Background(), assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}, assistanttools.DraftRequest{
				Title:   "Spring candles",
				Content: tt.content,
			})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Spring candles", info.Title)
			require.NotNil(t, captured)
			assert.Equal(t, tt.wantForm, captured.Format)
			// Markdown is converted to TipTap JSON on write (handler parity).
			assert.Contains(t, captured.Content, "spring range")
		})
	}
}

func TestAssistantCommentPortReply(t *testing.T) {
	tests := []struct {
		name       string
		approveErr error
		wantErr    bool
	}{
		{
			name: "success - reply approved and public",
		},
		{
			name:       "error - approval failure deletes the reply so a retry cannot duplicate it",
			approveErr: errors.New("update failed"),
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := commentmocks.NewMockCommentRepository(t)
			repo.On("Create", mock.Anything, mock.Anything).Run(func(args mock.Arguments) {
				args.Get(1).(*commentdomain.Comment).ID = 77
			}).Return(nil)
			repo.On("UpdateStatus", mock.Anything, 77, commentdomain.CommentStatusApproved).Return(tt.approveErr)
			deleted := false
			repo.On("Delete", mock.Anything, 77).Run(func(mock.Arguments) {
				deleted = true
			}).Return(nil).Maybe()
			service := commentdomain.NewService(repo, commentdomain.WithAllowCommentsChecker(func(context.Context, int) (bool, error) {
				return true, nil
			}))
			port := NewAssistantCommentPort(service)

			info, err := port.Reply(context.Background(), assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}, 42, "Thanks!")
			if tt.wantErr {
				require.Error(t, err)
				assert.True(t, deleted, "failed reply must be deleted")
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 77, info.ID)
			assert.Equal(t, string(commentdomain.CommentStatusApproved), info.Status)
			assert.False(t, deleted)
		})
	}
}

func TestAssistantThemePortGeneratePinsName(t *testing.T) {
	tests := []struct {
		name     string
		brief    assistanttools.ThemeBrief
		wantName string
		wantErr  bool
	}{
		{
			name:     "success - requested name is installed even when the model picks another",
			brief:    assistanttools.ThemeBrief{Name: "candle-shop", Description: "A warm candle shop", Style: "warm"},
			wantName: "candle-shop",
		},
		{
			name:    "error - description is still required",
			brief:   assistanttools.ThemeBrief{Name: "candle-shop", Description: "  "},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			generation := thememocks.NewMockThemeGenerationService(t)
			var gotBrief themegendomain.Brief
			generation.EXPECT().GenerateTheme(mock.Anything, mock.Anything, mock.Anything, mock.Anything).
				Run(func(_ context.Context, brief themegendomain.Brief, _ themegendomain.Edition, _ themegendomain.ThemeSources) {
					gotBrief = brief
				}).
				Return(themegendomain.NewTheme("model-picked", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
				}, ""), nil).
				Maybe()
			installed := map[string]themegendomain.Theme{}
			store := thememocks.NewMockThemeStore(t)
			store.EXPECT().Install(mock.Anything, mock.Anything).
				Run(func(_ context.Context, theme themegendomain.Theme) {
					installed[theme.Name] = theme
				}).
				Return(nil).
				Maybe()
			service := themegendomain.NewService(
				generation,
				nil,
				store,
				nil,
				themegendomain.EditionBlog,
			)
			port := NewAssistantThemePort(service, themeActivation{}, themegendomain.EditionBlog, nil)

			info, err := port.Generate(
				context.Background(),
				assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"},
				tt.brief,
			)
			if tt.wantErr {
				require.Error(t, err)
				assert.Empty(t, installed)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, info.Name)
			assert.Contains(t, installed, tt.wantName)
			assert.NotContains(t, installed, "model-picked")
			// The name rides on the brief struct, not in the prose.
			assert.Equal(t, tt.brief.Name, gotBrief.Name)
			assert.Equal(t, "A warm candle shop", gotBrief.Description)
		})
	}
}

func TestAssistantThemePortActivateDeactivate(t *testing.T) {
	tests := []struct {
		name       string
		action     string
		themeName  string
		files      map[string]string
		reloadErr  bool
		wantErr    bool
		wantActive string
	}{
		{
			name:       "success - activate a valid theme",
			action:     "activate",
			themeName:  "candle-shop",
			files:      map[string]string{"static/base.css": ":root{}"},
			wantActive: "candle-shop",
		},
		{
			name:      "error - activate refuses an invalid theme",
			action:    "activate",
			themeName: "candle-shop",
			files:     map[string]string{"static/base.css": ":root{"},
			wantErr:   true,
		},
		{
			name:      "error - activate refuses a missing theme",
			action:    "activate",
			themeName: "missing-shop",
			wantErr:   true,
		},
		{
			name:       "success - deactivate clears the active theme",
			action:     "deactivate",
			themeName:  "candle-shop",
			wantActive: "",
		},
		{
			name:       "error - deactivate restores the previous theme when reload fails",
			action:     "deactivate",
			themeName:  "candle-shop",
			reloadErr:  true,
			wantErr:    true,
			wantActive: "candle-shop",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			themesRoot := filepath.Join(dir, "themes")
			require.NoError(t, os.MkdirAll(filepath.Join(themesRoot, "candle-shop"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(dir, "config.toml"), []byte(""), 0o644))
			cfg := &config.Config{
				ConfigDir:  dir,
				ConfigFile: "config.toml",
				ThemesDir:  themesRoot,
			}
			activation := NewThemeActivation(cfg)
			if tt.action == "deactivate" {
				require.NoError(t, activation.SaveActive(context.Background(), "candle-shop"))
			}
			themes := map[string]themegendomain.Theme{}
			if tt.files != nil {
				themes["candle-shop"] = themegendomain.NewTheme("candle-shop", themegendomain.EditionBlog, tt.files, "")
			}
			store := thememocks.NewMockThemeStore(t)
			store.EXPECT().Get(mock.Anything, mock.Anything).RunAndReturn(
				func(_ context.Context, name string) (themegendomain.Theme, error) {
					theme, ok := themes[name]
					if !ok {
						return themegendomain.Theme{}, themegendomain.ErrThemeNotFound
					}
					return theme, nil
				},
			).Maybe()
			service := themegendomain.NewService(
				nil,
				nil,
				store,
				nil,
				themegendomain.EditionBlog,
			)
			reloader := func(context.Context) error {
				if tt.reloadErr {
					return errors.New("reload failed")
				}
				return nil
			}
			port := NewAssistantThemePort(service, activation, themegendomain.EditionBlog, reloader)

			var err error
			if tt.action == "activate" {
				err = port.Activate(context.Background(), tt.themeName)
			} else {
				err = port.Deactivate(context.Background())
			}
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantActive, activation.ActiveTheme(context.Background()))
		})
	}
}

func TestReviseAdapterError(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name           string
		err            error
		unavailable    error
		tooLarge       error
		grantsChanged  error
		changedMessage string
		wantErrIs      error
		wantMessage    string
		wantSame       bool
	}{
		{
			name:        "success - theme generation unavailable maps to model unavailable",
			err:         themegendomain.ErrGenerationUnavailable,
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - plugin generation unavailable maps to model unavailable",
			err:         plugingendomain.ErrGenerationUnavailable,
			unavailable: plugingendomain.ErrGenerationUnavailable,
			tooLarge:    plugingendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - module generation unavailable maps to model unavailable",
			err:         modgendomain.ErrGenerationUnavailable,
			unavailable: modgendomain.ErrGenerationUnavailable,
			tooLarge:    modgendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - wrapped theme too-large maps to a validation error",
			err:         fmt.Errorf("%w: %w: previous files exceed the budget", themegendomain.ErrReviseTooLarge, themegendomain.ErrGenerationFailed),
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:        "success - plugin too-large maps to a validation error",
			err:         plugingendomain.ErrReviseTooLarge,
			unavailable: plugingendomain.ErrGenerationUnavailable,
			tooLarge:    plugingendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:        "success - module too-large maps to a validation error",
			err:         modgendomain.ErrReviseTooLarge,
			unavailable: modgendomain.ErrGenerationUnavailable,
			tooLarge:    modgendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:           "success - plugin grants changed maps to a validation error",
			err:            fmt.Errorf("%w: %w: a revision keeps its grants", plugingendomain.ErrReviseGrantsChanged, plugingendomain.ErrGenerationFailed),
			unavailable:    plugingendomain.ErrGenerationUnavailable,
			tooLarge:       plugingendomain.ErrReviseTooLarge,
			grantsChanged:  plugingendomain.ErrReviseGrantsChanged,
			changedMessage: "a revision keeps hooks and capabilities; generate a new plugin instead",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "a revision keeps hooks and capabilities; generate a new plugin instead",
		},
		{
			name:           "success - theme not generated maps to a validation error",
			err:            fmt.Errorf("%w: only generated themes can be revised", themegendomain.ErrThemeNotGenerated),
			unavailable:    themegendomain.ErrGenerationUnavailable,
			tooLarge:       themegendomain.ErrReviseTooLarge,
			grantsChanged:  themegendomain.ErrThemeNotGenerated,
			changedMessage: "only generated themes can be revised",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "only generated themes can be revised",
		},
		{
			name:           "success - module surfaces changed maps to a validation error",
			err:            fmt.Errorf("%w: %w: a revision keeps its declared surfaces", modgendomain.ErrReviseSurfacesChanged, modgendomain.ErrGenerationFailed),
			unavailable:    modgendomain.ErrGenerationUnavailable,
			tooLarge:       modgendomain.ErrReviseTooLarge,
			grantsChanged:  modgendomain.ErrReviseSurfacesChanged,
			changedMessage: "a revision keeps its declared surfaces; generate a new module instead",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "a revision keeps its declared surfaces; generate a new module instead",
		},
		{
			name:        "success - other errors pass through unchanged",
			err:         boom,
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantSame:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapped := reviseAdapterError(tt.err, tt.unavailable, tt.tooLarge, tt.grantsChanged, tt.changedMessage)
			if tt.wantSame {
				assert.Equal(t, tt.err, mapped)
				return
			}
			require.ErrorIs(t, mapped, tt.wantErrIs)
			if tt.wantMessage != "" {
				assert.Contains(t, mapped.Error(), tt.wantMessage)
			}
		})
	}
}

func TestRestoreAdapterError(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name             string
		err              error
		notFound         error
		revisionNotFound error
		wantErrIs        error
		wantMessage      string
		wantSame         bool
	}{
		{
			name:             "success - theme not found maps to a validation error",
			err:              themegendomain.ErrThemeNotFound,
			notFound:         themegendomain.ErrThemeNotFound,
			revisionNotFound: themegendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - plugin revision not found maps to a validation error",
			err:              plugingendomain.ErrRevisionNotFound,
			notFound:         plugingendomain.ErrProjectNotFound,
			revisionNotFound: plugingendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - module project not found maps to a validation error",
			err:              modgendomain.ErrProjectNotFound,
			notFound:         modgendomain.ErrProjectNotFound,
			revisionNotFound: modgendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - other errors pass through unchanged",
			err:              boom,
			notFound:         themegendomain.ErrThemeNotFound,
			revisionNotFound: themegendomain.ErrRevisionNotFound,
			wantSame:         true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapped := restoreAdapterError(tt.err, tt.notFound, tt.revisionNotFound)
			if tt.wantSame {
				assert.Equal(t, tt.err, mapped)
				return
			}
			require.ErrorIs(t, mapped, tt.wantErrIs)
			assert.Contains(t, mapped.Error(), tt.wantMessage)
		})
	}
}

func TestAssistantModulePortApplied(t *testing.T) {
	tests := []struct {
		name       string
		projects   []modgendomain.InstalledProject
		moduleName string
		want       bool
		wantErr    bool
	}{
		{
			name:       "success - absent module reads as not applied without an error",
			projects:   []modgendomain.InstalledProject{},
			moduleName: "gone",
			want:       false,
		},
		{
			name:       "success - applied module reports applied",
			projects:   []modgendomain.InstalledProject{modgendomain.NewInstalledProject("forum", nil, 0, time.Time{}, "generated", true)},
			moduleName: "forum",
			want:       true,
		},
		{
			name:       "success - unapplied module reports not applied",
			projects:   []modgendomain.InstalledProject{modgendomain.NewInstalledProject("forum", nil, 0, time.Time{}, "generated", false)},
			moduleName: "forum",
			want:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := modgenmocks.NewMockProjectStore(t)
			store.EXPECT().List(mock.Anything).Return(tt.projects, nil).Once()
			service := modgendomain.NewService(nil, nil, store, nil)
			port := NewAssistantModulePort(service)

			applied, err := port.Applied(context.Background(), tt.moduleName)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.want, applied)
		})
	}
}

func TestAssistantRevisePortNotGenerated(t *testing.T) {
	tests := []struct {
		name        string
		kind        string
		wantMessage string
		wantErr     bool
	}{
		{
			name:        "error - hand-placed plugin maps to a validation error",
			kind:        "plugin",
			wantMessage: "only generated plugins can be revised",
			wantErr:     true,
		},
		{
			name:        "error - hand-placed module maps to a validation error",
			kind:        "module",
			wantMessage: "only generated modules can be revised",
			wantErr:     true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var err error
			switch tt.kind {
			case "plugin":
				previous := plugingendomain.NewProject(
					"my-plugin",
					"go",
					[]string{"before_save"},
					[]string{"log_info"},
					map[string]string{"main.go": "package main\n"},
					"",
				)
				previous.ManifestMissing = true
				store := plugingenmocks.NewMockProjectStore(t)
				store.EXPECT().Get(mock.Anything, mock.Anything).Return(previous, nil).Once()
				service := plugingendomain.NewService(nil, nil, store, nil)
				port := NewAssistantPluginPort(service)
				_, err = port.Revise(context.Background(), assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}, "my-plugin", []string{"shorter log"})
			case "module":
				previous := modgendomain.NewProject(
					"forum",
					[]string{"routes"},
					map[string]string{"module.go": "package forum\n"},
					"",
				)
				previous.ManifestMissing = true
				store := modgenmocks.NewMockProjectStore(t)
				store.EXPECT().Get(mock.Anything, mock.Anything).Return(previous, nil).Once()
				service := modgendomain.NewService(nil, nil, store, nil)
				port := NewAssistantModulePort(service)
				_, err = port.Revise(context.Background(), assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}, "forum", []string{"add a health route"})
			}
			if tt.wantErr {
				require.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), tt.wantMessage)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestAssistantSitePortSummaryListsLivePostTypes(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(service *posttype.Service)
		want    []string
		wantErr bool
	}{
		{
			name: "success - a type registered after startup is listed at once",
			setup: func(service *posttype.Service) {
				require.NoError(t, service.Register(posttype.PostType{
					Name:     "Recipe",
					Slug:     "recipe",
					Supports: []string{"title", "content"},
				}))
			},
			want: []string{"comment", "media", "page", "post", "recipe"},
		},
		{
			name: "success - built-ins alone when nothing is registered",
			want: []string{"comment", "media", "page", "post"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			service := posttype.NewService()
			if tt.setup != nil {
				tt.setup(service)
			}
			port := NewAssistantSitePort(themeActivation{}, nil, service, true, false, "en")

			raw, err := port.Summary(context.Background())

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			var summary struct {
				PostTypes []string `json:"postTypes"`
			}
			require.NoError(t, json.Unmarshal(raw, &summary))
			assert.Equal(t, tt.want, summary.PostTypes)
		})
	}
}
