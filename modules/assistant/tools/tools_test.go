package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"testing"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var errBoom = errors.New("boom")

// stubPorts records every call across all four tool ports.
type stubPorts struct {
	brief       *assistantdomain.SiteBrief
	summary     json.RawMessage
	themes      map[string]tools.ThemeInfo
	active      string
	content     map[int]tools.ContentInfo
	comments    map[int]tools.CommentInfo
	nextContent int
	nextComment int

	generated     []tools.ThemeBrief
	generateName  string
	activated     []string
	deactivated   int
	deletedThemes []string
	drafts        []tools.DraftRequest
	deletedDrafts []int
	replies       int
	deletedCmts   []int
	statuses      []string
	searchLimit   int

	plugins          map[string]tools.PluginInfo
	modules          map[string]tools.ModuleInfo
	revisedThemes    []string
	revisedPlugins   []string
	revisedModules   []string
	restoredThemes   []string
	restoredPlugins  []string
	restoredModules  []string
	generatedPlugins []tools.PluginBrief
	generatedModules []tools.ModuleBrief
	deletedPlugins   []string
	builtPlugins     map[string]bool
	reviseErr        error
	deletedModules   []string
	nextPlugin       int
	nextModule       int
}

func newStubPorts() *stubPorts {
	return &stubPorts{
		summary:      json.RawMessage(`{"theme":"default"}`),
		themes:       map[string]tools.ThemeInfo{},
		content:      map[int]tools.ContentInfo{},
		comments:     map[int]tools.CommentInfo{17: {ID: 17, ContentID: 42, Author: "Ana", Text: "Do you ship?", Status: "approved"}},
		plugins:      map[string]tools.PluginInfo{},
		builtPlugins: map[string]bool{},
		modules:      map[string]tools.ModuleInfo{},
	}
}

func (s *stubPorts) Summary(_ context.Context) (json.RawMessage, error) { return s.summary, nil }

func (s *stubPorts) GetBrief(_ context.Context) (*assistantdomain.SiteBrief, error) {
	return s.brief, nil
}

func (s *stubPorts) PutBrief(_ context.Context, brief assistantdomain.SiteBrief, _ int) error {
	copy := brief
	s.brief = &copy
	return nil
}

func (s *stubPorts) themeList(_ context.Context) ([]tools.ThemeInfo, error) {
	out := make([]tools.ThemeInfo, 0, len(s.themes))
	for _, theme := range s.themes {
		out = append(out, theme)
	}
	return out, nil
}

func (s *stubPorts) themeGet(_ context.Context, name string) (tools.ThemeInfo, error) {
	info, ok := s.themes[name]
	if !ok {
		return tools.ThemeInfo{}, errBoom
	}
	return info, nil
}

func (s *stubPorts) Active(_ context.Context) (string, error) { return s.active, nil }

func (s *stubPorts) Generate(_ context.Context, _ assistantdomain.Actor, brief tools.ThemeBrief) (tools.ThemeInfo, error) {
	s.generated = append(s.generated, brief)
	name := brief.Name
	if s.generateName != "" {
		name = s.generateName
	}
	info := tools.ThemeInfo{Name: name, Edition: "blog"}
	s.themes[info.Name] = info
	return info, nil
}

func (s *stubPorts) Activate(_ context.Context, name string) error {
	s.activated = append(s.activated, name)
	s.active = name
	return nil
}

func (s *stubPorts) Deactivate(_ context.Context) error {
	s.deactivated++
	s.active = ""
	return nil
}

func (s *stubPorts) Delete(_ context.Context, name string) error {
	s.deletedThemes = append(s.deletedThemes, name)
	delete(s.themes, name)
	return nil
}

func (s *stubPorts) Search(_ context.Context, _ string, limit int) ([]tools.ContentInfo, error) {
	s.searchLimit = limit
	return []tools.ContentInfo{{ID: 1, Title: "Candles", Slug: "candles", Status: "published", PostType: "post"}}, nil
}

func (s *stubPorts) contentGet(_ context.Context, id int) (tools.ContentInfo, error) {
	return s.content[id], nil
}

func (s *stubPorts) CreateDraft(_ context.Context, _ assistantdomain.Actor, req tools.DraftRequest) (tools.ContentInfo, error) {
	s.drafts = append(s.drafts, req)
	s.nextContent++
	info := tools.ContentInfo{ID: s.nextContent, Title: req.Title, Slug: "spring-candles", Status: "draft", PostType: req.PostType}
	s.content[info.ID] = info
	return info, nil
}

func (s *stubPorts) DeleteContent(_ context.Context, _ assistantdomain.Actor, id int) error {
	s.deletedDrafts = append(s.deletedDrafts, id)
	delete(s.content, id)
	return nil
}

func (s *stubPorts) commentList(_ context.Context, _ string) ([]tools.CommentInfo, error) {
	out := make([]tools.CommentInfo, 0)
	for _, comment := range s.comments {
		out = append(out, comment)
	}
	return out, nil
}

func (s *stubPorts) GetComment(_ context.Context, id int) (tools.CommentInfo, error) {
	comment, ok := s.comments[id]
	if !ok {
		return tools.CommentInfo{}, errBoom
	}
	return comment, nil
}

func (s *stubPorts) Reply(_ context.Context, _ assistantdomain.Actor, contentID int, text string) (tools.CommentInfo, error) {
	s.replies++
	s.nextComment = 100 + s.replies
	info := tools.CommentInfo{ID: s.nextComment, ContentID: contentID, Text: text, Status: "approved"}
	s.comments[info.ID] = info
	return info, nil
}

func (s *stubPorts) DeleteComment(_ context.Context, id int) error {
	s.deletedCmts = append(s.deletedCmts, id)
	delete(s.comments, id)
	return nil
}

func (s *stubPorts) SetStatus(_ context.Context, id int, status string) error {
	s.statuses = append(s.statuses, status)
	comment := s.comments[id]
	comment.Status = status
	s.comments[id] = comment
	return nil
}

type themeAdapter struct{ s *stubPorts }

func (a themeAdapter) List(ctx context.Context) ([]tools.ThemeInfo, error) { return a.s.themeList(ctx) }
func (a themeAdapter) Get(ctx context.Context, name string) (tools.ThemeInfo, error) {
	return a.s.themeGet(ctx, name)
}
func (a themeAdapter) Active(ctx context.Context) (string, error) { return a.s.Active(ctx) }
func (a themeAdapter) Generate(ctx context.Context, actor assistantdomain.Actor, brief tools.ThemeBrief) (tools.ThemeInfo, error) {
	return a.s.Generate(ctx, actor, brief)
}
func (a themeAdapter) Revise(ctx context.Context, actor assistantdomain.Actor, name string, feedback []string) (tools.ThemeInfo, error) {
	return a.s.themeRevise(ctx, name, feedback)
}
func (a themeAdapter) RestoreRevision(ctx context.Context, name string, number int) (tools.ThemeInfo, error) {
	return a.s.themeRestore(ctx, name, number)
}
func (a themeAdapter) Activate(ctx context.Context, name string) error {
	return a.s.Activate(ctx, name)
}
func (a themeAdapter) Deactivate(ctx context.Context) error          { return a.s.Deactivate(ctx) }
func (a themeAdapter) Delete(ctx context.Context, name string) error { return a.s.Delete(ctx, name) }

type contentAdapter struct{ s *stubPorts }

func (a contentAdapter) Search(ctx context.Context, query string, limit int) ([]tools.ContentInfo, error) {
	return a.s.Search(ctx, query, limit)
}
func (a contentAdapter) Get(ctx context.Context, id int) (tools.ContentInfo, error) {
	return a.s.contentGet(ctx, id)
}
func (a contentAdapter) CreateDraft(ctx context.Context, actor assistantdomain.Actor, req tools.DraftRequest) (tools.ContentInfo, error) {
	return a.s.CreateDraft(ctx, actor, req)
}
func (a contentAdapter) DeleteContent(ctx context.Context, actor assistantdomain.Actor, id int) error {
	return a.s.DeleteContent(ctx, actor, id)
}

type commentAdapter struct{ s *stubPorts }

func (a commentAdapter) List(ctx context.Context, status string) ([]tools.CommentInfo, error) {
	return a.s.commentList(ctx, status)
}
func (a commentAdapter) Get(ctx context.Context, id int) (tools.CommentInfo, error) {
	return a.s.GetComment(ctx, id)
}
func (a commentAdapter) Reply(ctx context.Context, actor assistantdomain.Actor, contentID int, text string) (tools.CommentInfo, error) {
	return a.s.Reply(ctx, actor, contentID, text)
}
func (a commentAdapter) DeleteComment(ctx context.Context, id int) error {
	return a.s.DeleteComment(ctx, id)
}
func (a commentAdapter) SetStatus(ctx context.Context, id int, status string) error {
	return a.s.SetStatus(ctx, id, status)
}

func catalog(stub *stubPorts) *tools.Registry {
	return tools.NewCatalog(tools.Deps{
		Site:     stub,
		Themes:   themeAdapter{s: stub},
		Content:  contentAdapter{s: stub},
		Comments: commentAdapter{s: stub},
		Plugins:  pluginAdapter{s: stub},
		Modules:  moduleAdapter{s: stub},
	})
}

func actor() assistantdomain.Actor {
	return assistantdomain.Actor{UserID: 1, Username: "admin", Role: "Admin"}
}

func TestSiteTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - summary and brief reads",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "site.summary", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "default")
				raw, err = reg.RunRead(context.Background(), actor(), "site.get_brief", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), `"exists":false`)
			},
		},
		{
			name: "success - get brief when stored",
			setup: func(stub *stubPorts) {
				stub.brief = &assistantdomain.SiteBrief{Business: "Candles"}
			},
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "site.get_brief", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "Candles")
			},
		},
		{
			name: "success - update brief plan apply undo",
			setup: func(stub *stubPorts) {
				stub.brief = &assistantdomain.SiteBrief{Business: "Old", Tone: "warm"}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"business":"New shop","avoid":"popups"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "site.update_brief", args)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.RiskLow, plan.Risk)
				assert.Contains(t, string(plan.Changes), "New shop")
				assert.Contains(t, string(plan.Changes), `"from":"Old"`)

				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: "site.update_brief", Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, plan.Fingerprint, fp)

				proposal := assistantdomain.Proposal{Kind: "site.update_brief", Arguments: args, Undo: plan.Undo}
				outcome, err := reg.ApplyChange(context.Background(), actor(), proposal)
				require.NoError(t, err)
				assert.Equal(t, "New shop", stub.brief.Business)
				assert.Equal(t, "warm", stub.brief.Tone)
				assert.Equal(t, "popups", stub.brief.Avoid)
				_ = outcome

				undoProposal := assistantdomain.Proposal{Kind: "site.update_brief", Arguments: args, Undo: plan.Undo}
				_, err = reg.UndoChange(context.Background(), actor(), undoProposal)
				require.NoError(t, err)
				assert.Equal(t, "Old", stub.brief.Business)
			},
		},
		{
			name:    "error - update brief unknown argument",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "site.update_brief", json.RawMessage(`{"bogus":"x"}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - update brief field too long",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				args, err := json.Marshal(map[string]any{"business": strings.Repeat("x", assistantdomain.MaxBriefFieldChars+1)})
				require.NoError(t, err)
				_, err = reg.PlanChange(context.Background(), actor(), "site.update_brief", args)
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestThemeTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - list and get themes",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Active: true}
				stub.active = "candle-shop"
			},
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "theme.list", json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "candle-shop")
				raw, err = reg.RunRead(context.Background(), actor(), "theme.get", json.RawMessage(`{"name":"candle-shop"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "candle-shop")
			},
		},
		{
			name:    "error - get theme bad name",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "theme.get", json.RawMessage(`{"name":"Bad Name"}`))
				require.Error(t, err)
			},
		},
		{
			name: "success - generate plan apply followup undo",
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"candle-shop","description":"A warm candle shop","style":"amber"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "theme.generate", args)
				require.NoError(t, err)
				assert.Equal(t, "theme:candle-shop:new", plan.Fingerprint)
				assert.Equal(t, assistantdomain.RiskMedium, plan.Risk)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "theme.generate", Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Contains(t, outcome.Label, "ready")
				assert.Contains(t, string(outcome.Followups), "activate")
				require.Len(t, stub.generated, 1)

				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: "theme.generate", Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "theme:candle-shop:exists", fp)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:   "theme.generate",
					Result: outcome.Result,
					Undo:   outcome.Undo,
				})
				require.NoError(t, err)
				assert.Contains(t, stub.deletedThemes, "candle-shop")
			},
		},
		{
			name: "error - generate plan refuses an existing theme name",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "theme.generate", json.RawMessage(`{"name":"candle-shop","description":"A warm candle shop"}`))
				require.Error(t, err)
				assert.Empty(t, stub.generated)
			},
		},
		{
			name: "error - generate apply removes a differently named install",
			setup: func(stub *stubPorts) {
				stub.generateName = "other-shop"
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"candle-shop","description":"A warm candle shop"}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "theme.generate", Arguments: args})
				require.Error(t, err)
				assert.Contains(t, stub.deletedThemes, "other-shop")
				_, installed := stub.themes["other-shop"]
				assert.False(t, installed)
			},
		},
		{
			name:    "error - generate plan bad description",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "theme.generate", json.RawMessage(`{"name":"x-shop","description":""}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - generate plan refuses a one character name",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "theme.generate", json.RawMessage(`{"name":"x","description":"A tiny shop"}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.generated)
			},
		},
		{
			name:    "error - generate plan refuses a name over fifty characters",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "theme.generate", json.RawMessage(`{"name":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","description":"A long named shop"}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.generated)
			},
		},
		{
			name:    "error - generate plan refuses a reserved name",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "theme.generate", json.RawMessage(`{"name":"theme-default","description":"A reserved shop"}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.generated)
			},
		},
		{
			name: "error - generate undo refuses the active theme",
			setup: func(stub *stubPorts) {
				stub.active = "candle-shop"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Active: true}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:   "theme.generate",
					Result: json.RawMessage(`{"theme":"candle-shop"}`),
					Undo:   json.RawMessage(`{"theme":"candle-shop","action":"delete"}`),
				})
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrThemeActive)
				assert.Empty(t, stub.deletedThemes)
			},
		},
		{
			name: "success - activate captures previous and undo restores",
			setup: func(stub *stubPorts) {
				stub.active = "default"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop"}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"candle-shop"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "theme.activate", args)
				require.NoError(t, err)
				assert.Contains(t, string(plan.Undo), "default")

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "theme.activate", Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Equal(t, "candle-shop", stub.active)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "theme.activate", Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Equal(t, "default", stub.active)
			},
		},
		{
			name: "success - activate undo with no previous deactivates",
			setup: func(stub *stubPorts) {
				stub.active = ""
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind: "theme.activate",
					Undo: json.RawMessage(`{"previous":""}`),
				})
				require.NoError(t, err)
				assert.Equal(t, 1, stub.deactivated)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestContentTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - search caps limit and get works",
			setup: func(stub *stubPorts) {
				stub.content[5] = tools.ContentInfo{ID: 5, Title: "Hello", Slug: "hello"}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "content.search", json.RawMessage(`{"query":"candle"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "Candles")
				assert.Equal(t, 10, stub.searchLimit)
				raw, err = reg.RunRead(context.Background(), actor(), "content.get", json.RawMessage(`{"id":5}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "Hello")
			},
		},
		{
			name:    "error - search requires query",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "content.search", json.RawMessage(`{"query":"  "}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - get requires positive id",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "content.get", json.RawMessage(`{"id":0}`))
				require.Error(t, err)
			},
		},
		{
			name: "success - create draft plan apply undo",
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"title":"Spring candles","content":"Our spring range is here.","postType":"post"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "content.create_draft", args)
				require.NoError(t, err)
				assert.Contains(t, plan.Fingerprint, "content:")
				assert.Contains(t, string(plan.Preview), "Our spring range is here.")
				assert.Contains(t, string(plan.Changes), "Our spring range is here.")
				descriptor, ok := reg.Descriptor("content.create_draft")
				require.True(t, ok)
				assert.NotContains(t, string(descriptor.Example), "<p>")

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "content.create_draft", Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "/admin/content/1/edit", outcome.Link)
				require.Len(t, stub.drafts, 1)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "content.create_draft", Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Len(t, stub.deletedDrafts, 1)
			},
		},
		{
			name: "error - draft undo refuses a published post",
			setup: func(stub *stubPorts) {
				stub.content[7] = tools.ContentInfo{ID: 7, Title: "Live", Status: "published", PostType: "post"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{
					Kind:   "content.create_draft",
					Result: json.RawMessage(`{"contentId":7}`),
				})
				require.Error(t, err)
				assert.Empty(t, stub.deletedDrafts)
			},
		},
		{
			name:    "error - draft requires title",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "content.create_draft", json.RawMessage(`{"title":"","content":"x"}`))
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestCommentTools(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - list comments",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"status":"approved"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "Ana")
			},
		},
		{
			name:    "error - list bad status",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"status":"bogus"}`))
				require.Error(t, err)
			},
		},
		{
			name: "success - read one comment by id",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				raw, err := reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"commentId":17}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), `"ID":17`)
				assert.Contains(t, string(raw), "Do you ship?")
			},
		},
		{
			name:    "error - read a comment that does not exist by id",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"commentId":999}`))
				require.Error(t, err)
			},
		},
		{
			name:    "error - commentId and status together",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(
					context.Background(),
					actor(),
					"comment.list",
					json.RawMessage(`{"commentId":17,"status":"pending"}`),
				)
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
			},
		},
		{
			name:    "error - read a comment with a non-positive id",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"commentId":0}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				_, err = reg.RunRead(context.Background(), actor(), "comment.list", json.RawMessage(`{"commentId":-3}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
			},
		},
		{
			name: "success - reply plan apply undo high risk",
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"commentId":17,"text":"Thanks — yes we ship."}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "comment.reply", args)
				require.NoError(t, err)
				assert.Equal(t, assistantdomain.RiskHigh, plan.Risk)
				assert.Contains(t, string(plan.Changes), "Do you ship?")
				assert.Contains(t, string(plan.Changes), "Thanks")

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "comment.reply", Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, 1, stub.replies)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "comment.reply", Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.NotEmpty(t, stub.deletedCmts)
			},
		},
		{
			name: "success - moderate plan apply undo",
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"commentId":17,"action":"spam"}`)
				plan, err := reg.PlanChange(context.Background(), actor(), "comment.moderate", args)
				require.NoError(t, err)
				assert.Equal(t, "comment:17:approved", plan.Fingerprint)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "comment.moderate", Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Equal(t, "spam", stub.comments[17].Status)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "comment.moderate", Arguments: args, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Equal(t, "approved", stub.comments[17].Status)
			},
		},
		{
			name:    "error - moderate bad action",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "comment.moderate", json.RawMessage(`{"commentId":17,"action":"explode"}`))
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestCommentListDescriptorExample(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - example shows the common listing ask",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			descriptor, ok := catalog(newStubPorts()).Descriptor("comment.list")
			require.True(t, ok)
			assert.Equal(t, `{"status":"pending"}`, string(descriptor.Example))
			// The by-id form stays in the purpose (with its exact
			// shape, so the model need not guess the field name),
			// and still runs.
			assert.Contains(t, descriptor.Purpose, `{"commentId":17}`)
		})
	}
}

func TestRegistryFollowUps(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - descriptors cover the catalog",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				assert.Len(t, reg.Descriptors(), 22)
				descriptor, ok := reg.Descriptor("theme.generate")
				assert.True(t, ok)
				assert.Equal(t, "change", descriptor.Kind)
				_, ok = reg.Descriptor("nope")
				assert.False(t, ok)
			},
		},
		{
			name:    "error - unknown read tool",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.RunRead(context.Background(), actor(), "nope", json.RawMessage(`{}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrToolNotFound)
			},
		},
		{
			name:    "error - unknown change tool",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.PlanChange(context.Background(), actor(), "nope", json.RawMessage(`{}`))
				require.Error(t, err)
			},
		},
		{
			name: "success - activate follow-up on generated theme",
			setup: func(stub *stubPorts) {
				stub.active = "default"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop"}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				proposal := assistantdomain.Proposal{
					Kind:      "theme.generate",
					Result:    json.RawMessage(`{"theme":"candle-shop"}`),
					Arguments: json.RawMessage(`{"name":"candle-shop"}`),
					Undo:      json.RawMessage(`{"theme":"candle-shop","action":"delete"}`),
				}
				outcome, err := reg.ApplyFollowUp(context.Background(), actor(), proposal, assistantdomain.FollowUpActivate)
				require.NoError(t, err)
				assert.Equal(t, "candle-shop", stub.active)
				assert.Contains(t, outcome.Label, "live")

				// Undoing the followup proposal restores the previous theme.
				followup := assistantdomain.Proposal{Kind: "followup", Result: outcome.Result, Undo: outcome.Undo}
				_, err = reg.UndoChange(context.Background(), actor(), followup)
				require.NoError(t, err)
				assert.Equal(t, "default", stub.active)
			},
		},
		{
			name:    "error - follow-up on wrong kind",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.ApplyFollowUp(context.Background(), actor(), assistantdomain.Proposal{Kind: "content.create_draft"}, assistantdomain.FollowUpActivate)
				require.Error(t, err)
			},
		},
		{
			name:    "error - undo of undo kind refused",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: "undo"})
				require.Error(t, err)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestPluginGenerateHooksRequired(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T, reg *tools.Registry)
		wantErr bool
	}{
		{
			name: "success - descriptor states hooks are required and lists the six",
			run: func(t *testing.T, reg *tools.Registry) {
				descriptor, ok := reg.Descriptor(assistantdomain.ToolPluginGenerate)
				require.True(t, ok)
				assert.Contains(t, descriptor.Purpose, "Hooks are required")
				for _, hook := range []string{"before_save", "after_publish", "before_delete", "after_create", "after_unpublish", "on_plugin_loaded"} {
					assert.Contains(t, descriptor.Purpose, hook)
				}
			},
		},
		{
			name:    "error - plugin generate without hooks enumerates the hooks",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry) {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginGenerate, json.RawMessage(`{"description":"Uppercase titles"}`))
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				var validationErr *assistantdomain.ValidationError
				require.ErrorAs(t, err, &validationErr)
				for _, hook := range []string{"before_save", "after_publish", "before_delete", "after_create", "after_unpublish", "on_plugin_loaded"} {
					assert.Contains(t, validationErr.Error(), hook)
				}
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, catalog(newStubPorts()))
		})
	}
}
