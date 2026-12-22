package assistant_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"io/fs"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/conformance"
	"github.com/aristorinjuang/lesstruct/kernel/database"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/assistant"
	"github.com/aristorinjuang/lesstruct/modules/assistant/agent"
	"github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistantstore "github.com/aristorinjuang/lesstruct/modules/assistant/store"
	assistanttestutil "github.com/aristorinjuang/lesstruct/modules/assistant/testutil"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// stubRoles trusts only "Admin".
type stubRoles struct{}

func (stubRoles) IsAdmin(name string) bool { return name == "Admin" }

// stubThemePort is an in-memory ThemePort.
type stubThemePort struct {
	themes map[string]assistanttools.ThemeInfo
	active string
}

func (s *stubThemePort) List(context.Context) ([]assistanttools.ThemeInfo, error) {
	out := make([]assistanttools.ThemeInfo, 0, len(s.themes))
	for _, theme := range s.themes {
		out = append(out, theme)
	}
	return out, nil
}

func (s *stubThemePort) Get(_ context.Context, name string) (assistanttools.ThemeInfo, error) {
	info, ok := s.themes[name]
	if !ok {
		return assistanttools.ThemeInfo{}, errNotFound
	}
	return info, nil
}

func (s *stubThemePort) Active(context.Context) (string, error) { return s.active, nil }

func (s *stubThemePort) Generate(_ context.Context, _ assistantdomain.Actor, brief assistanttools.ThemeBrief) (assistanttools.ThemeInfo, error) {
	info := assistanttools.ThemeInfo{Name: brief.Name, Edition: "blog"}
	s.themes[info.Name] = info
	return info, nil
}

func (s *stubThemePort) Revise(_ context.Context, _ assistantdomain.Actor, name string, _ []string) (assistanttools.ThemeInfo, error) {
	info, ok := s.themes[name]
	if !ok {
		return assistanttools.ThemeInfo{}, errNotFound
	}
	info.Revision++
	s.themes[name] = info
	return info, nil
}

func (s *stubThemePort) RestoreRevision(_ context.Context, name string, _ int) (assistanttools.ThemeInfo, error) {
	info, ok := s.themes[name]
	if !ok {
		return assistanttools.ThemeInfo{}, errNotFound
	}
	info.Revision++
	s.themes[name] = info
	return info, nil
}

func (s *stubThemePort) Activate(_ context.Context, name string) error {
	s.active = name
	return nil
}

func (s *stubThemePort) Deactivate(context.Context) error {
	s.active = ""
	return nil
}

func (s *stubThemePort) Delete(_ context.Context, name string) error {
	delete(s.themes, name)
	return nil
}

var errNotFound = errString("theme not found")

type errString string

func (e errString) Error() string { return string(e) }

// stubSitePort is an in-memory SitePort.
type stubSitePort struct {
	themePort *stubThemePort
	brief     *assistantdomain.SiteBrief
}

func (s *stubSitePort) Summary(context.Context) (json.RawMessage, error) {
	return json.Marshal(map[string]any{"theme": s.themePort.active})
}

func (s *stubSitePort) GetBrief(context.Context) (*assistantdomain.SiteBrief, error) {
	return s.brief, nil
}

func (s *stubSitePort) PutBrief(_ context.Context, brief assistantdomain.SiteBrief, _ int) error {
	copy := brief
	s.brief = &copy
	return nil
}

// e2eJobs adapts the kernel runner to the module's JobEnqueuer seam.
type e2eJobs struct {
	runner  *jobs.Runner
	service *assistantdomain.Service
}

func (j *e2eJobs) EnqueueTurn(ctx context.Context, actor assistantdomain.Actor, conversationID int64, messageID int64) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_turn", BudgetSeconds: 120}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		if err := j.service.RunTurn(jobCtx, actor, conversationID, messageID); err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "turn_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	return job.ID, err
}

func (j *e2eJobs) EnqueueApply(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_apply", BudgetSeconds: 300}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		if _, err := j.service.RunProposal(jobCtx, actor, proposalID); err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "apply_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	return job.ID, err
}

type e2eStack struct {
	router  *chi.Mux
	themes  *stubThemePort
	service *assistantdomain.Service
	model   *assistanttestutil.ScriptedModel
}

func newE2EStack(t *testing.T, model *assistanttestutil.ScriptedModel, sendsPerMinute int) *e2eStack {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	schema, err := os.ReadFile(filepath.Join("migrations", "sqlite", "000001_assistant.up.sql"))
	require.NoError(t, err)
	_, err = db.Exec(string(schema))
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	repo := assistantstore.New(db, database.SQLiteDialect())
	themes := &stubThemePort{
		themes: map[string]assistanttools.ThemeInfo{},
		active: "default",
	}
	site := &stubSitePort{themePort: themes}
	catalog := assistanttools.NewCatalog(assistanttools.Deps{Site: site, Themes: themes})
	loop := agent.NewAgent(model, catalog)
	hub := api.NewHub()
	service := assistantdomain.NewService(repo,
		assistantdomain.WithTurnRunner(loop),
		assistantdomain.WithCatalog(catalog),
		assistantdomain.WithPublisher(hub),
		assistantdomain.WithConfig(assistantdomain.Config{Enabled: true, MaxReadRounds: 3, SendsPerMinute: sendsPerMinute}),
	)
	runner := jobs.NewRunner(jobs.NewMemoryStore())
	module := assistant.New(
		assistant.WithService(service),
		assistant.WithRepository(repo),
		assistant.WithAgent(loop),
		assistant.WithTools(catalog),
		assistant.WithJobs(&e2eJobs{runner: runner, service: service}),
		assistant.WithIsAdmin(stubRoles{}),
		assistant.WithPublisher(hub),
		assistant.WithSendLimit(sendsPerMinute),
		assistant.WithHandlerOptions(api.WithStreamTiming(20*time.Millisecond, 400*time.Millisecond)),
	)
	require.NoError(t, module.Init(kernel.NewHost(nil)))

	router := chi.NewRouter()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			role := r.Header.Get("X-Test-Role")
			if role == "" {
				role = "Admin"
			}
			principal := kernel.Principal{ID: "1", Username: "admin", Roles: []string{role}}
			next.ServeHTTP(w, r.WithContext(kernel.ContextWithPrincipal(r.Context(), principal)))
		})
	})
	module.RegisterRoutes(router)
	return &e2eStack{router: router, themes: themes, service: service, model: model}
}

func (s *e2eStack) do(t *testing.T, method string, path string, body string, headers map[string]string) *httptest.ResponseRecorder {
	t.Helper()
	var reader *strings.Reader
	if body != "" {
		reader = strings.NewReader(body)
	} else {
		reader = strings.NewReader("")
	}
	req := httptest.NewRequest(method, path, reader)
	req.Header.Set("Content-Type", "application/json")
	for key, value := range headers {
		req.Header.Set(key, value)
	}
	recorder := httptest.NewRecorder()
	s.router.ServeHTTP(recorder, req)
	return recorder
}

func decodeData[T any](t *testing.T, recorder *httptest.ResponseRecorder) T {
	t.Helper()
	var envelope struct {
		Data T `json:"data"`
	}
	require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &envelope))
	return envelope.Data
}

func TestModuleLifecycle(t *testing.T) {
	tests := []struct {
		name    string
		build   func() *assistant.Module
		wantErr bool
	}{
		{
			name:    "error - bare module refused",
			build:   func() *assistant.Module { return assistant.New() },
			wantErr: true,
		},
		{
			name: "error - missing jobs refused",
			build: func() *assistant.Module {
				return assistant.New(
					assistant.WithService(assistantdomain.NewService(nil)),
				)
			},
			wantErr: true,
		},
		{
			name: "success - fully wired module initializes",
			build: func() *assistant.Module {
				return assistant.New(
					assistant.WithService(assistantdomain.NewService(nil)),
					assistant.WithJobs(&e2eJobs{}),
					assistant.WithIsAdmin(stubRoles{}),
				)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			module := tt.build()
			assert.Equal(t, assistant.Name, module.Name())
			assert.Equal(t, assistant.Version, module.Version())
			assert.Equal(t, []string{"users"}, module.Requires())
			assert.Empty(t, module.Optional())
			err := module.Init(kernel.NewHost(nil))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			require.NoError(t, module.Shutdown())
		})
	}
}

func TestModuleMigrationsAndManifest(t *testing.T) {
	tests := []struct {
		name string
	}{
		{name: "success - migration layout and manifest conformance"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			module := assistant.New()
			migrations := module.Migrations()
			require.NotNil(t, migrations)
			for _, driver := range []string{"sqlite", "postgresql", "mysql"} {
				entries, err := fs.ReadDir(migrations, driver)
				require.NoError(t, err)
				names := make([]string, 0, len(entries))
				for _, entry := range entries {
					names = append(names, entry.Name())
				}
				assert.Contains(t, names, "000001_assistant.up.sql")
				assert.Contains(t, names, "000001_assistant.down.sql")
			}
			conformance.CheckAdminExtension(t, module)
			entries := module.AdminManifest().MenuEntries
			require.Len(t, entries, 1)
			assert.Equal(t, "Assistant", entries[0].Label)
			assert.Equal(t, "/assistant", entries[0].Path)
			assert.Equal(t, "sparkles", entries[0].Icon)
		})
	}
}

func TestAssistantEndToEnd(t *testing.T) {
	model := assistanttestutil.NewScriptedModel(
		assistanttestutil.NewStep("Let me check the theme.\n<<<ACTION>>>{\"tool\":\"site.summary\",\"arguments\":{}}<<<END>>>"),
		assistanttestutil.NewStep("Your live theme is the default one."),
		assistanttestutil.NewStep("I can create that theme for you. It takes about a minute.\n<<<ACTION>>>{\"tool\":\"theme.generate\",\"arguments\":{\"name\":\"candle-shop\",\"description\":\"A warm candle shop\",\"style\":\"warm amber\"}}<<<END>>>"),
	)
	stack := newE2EStack(t, model, 100)

	var convID int64
	var proposalID int64
	var followupID int64

	t.Run("create conversation", func(t *testing.T) {
		recorder := stack.do(t, http.MethodPost, "/assistant/conversations", `{"title":"Setup help"}`, nil)
		require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
		conv := decodeData[*assistantdomain.Conversation](t, recorder)
		convID = conv.ID
		assert.Equal(t, "Setup help", conv.Title)
	})

	t.Run("send with read tool round", func(t *testing.T) {
		body := `{"text":"which theme is live?","clientMessageId":"e2e-1"}`
		recorder := stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(convID)+"/messages", body, map[string]string{"Prefer": "wait"})
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		data := decodeData[struct {
			Message *assistantdomain.Message `json:"message"`
		}](t, recorder)
		require.NotNil(t, data.Message)
		assert.Equal(t, assistantdomain.MessageStateComplete, data.Message.State)
		assert.Contains(t, data.Message.Text, "default")
	})

	t.Run("change action becomes proposal", func(t *testing.T) {
		body := `{"text":"make a candle theme"}`
		recorder := stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(convID)+"/messages", body, map[string]string{"Prefer": "wait"})
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		data := decodeData[struct {
			Proposal *assistantdomain.Proposal `json:"proposal"`
		}](t, recorder)
		require.NotNil(t, data.Proposal)
		assert.Equal(t, assistantdomain.ProposalProposed, data.Proposal.State)
		assert.Equal(t, assistantdomain.ToolThemeGenerate, data.Proposal.Kind)
		proposalID = data.Proposal.ID
	})

	t.Run("confirm applies the proposal", func(t *testing.T) {
		recorder := stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposalID)+"/confirm", "", map[string]string{"Prefer": "wait"})
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		proposal := decodeData[struct {
			Proposal *assistantdomain.Proposal `json:"proposal"`
		}](t, recorder).Proposal
		require.NotNil(t, proposal)
		assert.Equal(t, assistantdomain.ProposalApplied, proposal.State)
		_, installed := stack.themes.themes["candle-shop"]
		assert.True(t, installed)
		assert.Contains(t, string(proposal.Followups), "activate")
	})

	t.Run("activate follow-up applies with one click", func(t *testing.T) {
		recorder := stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposalID)+"/follow-up", `{"action":"activate"}`, nil)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorded := decodeData[*assistantdomain.Proposal](t, recorder)
		assert.Equal(t, "followup", recorded.Kind)
		assert.Equal(t, assistantdomain.ProposalApplied, recorded.State)
		assert.Equal(t, "candle-shop", stack.themes.active)
		followupID = recorded.ID
	})

	t.Run("undo follow-up restores previous theme", func(t *testing.T) {
		recorder := stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(followupID)+"/follow-up", `{"action":"undo"}`, nil)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		recorded := decodeData[*assistantdomain.Proposal](t, recorder)
		assert.Equal(t, "undo", recorded.Kind)
		assert.Equal(t, "default", stack.themes.active)
	})

	t.Run("events resume after disconnect", func(t *testing.T) {
		recorder := stack.do(t, http.MethodGet, "/assistant/conversations/"+itoa(convID)+"/events?after=0", "", nil)
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		body := recorder.Body.String()
		assert.Contains(t, body, "event: hello")
		assert.Contains(t, body, "message.upserted")
		assert.Contains(t, body, "proposal.upserted")
	})

	t.Run("non admin refused", func(t *testing.T) {
		recorder := stack.do(t, http.MethodGet, "/assistant", "", map[string]string{"X-Test-Role": "Contributor"})
		assert.Equal(t, http.StatusForbidden, recorder.Code, recorder.Body.String())
	})
}

func TestAssistantReviseEndToEnd(t *testing.T) {
	model := assistanttestutil.NewScriptedModel(
		assistanttestutil.NewStep("I can revise that theme. It takes about a minute.\n<<<ACTION>>>{\"tool\":\"theme.revise\",\"arguments\":{\"name\":\"candle-shop\",\"feedback\":[\"make the header smaller\"]}}<<<END>>>"),
		assistanttestutil.NewStep("And again with warmer colors.\n<<<ACTION>>>{\"tool\":\"theme.revise\",\"arguments\":{\"name\":\"candle-shop\",\"feedback\":[\"warmer amber\"]}}<<<END>>>"),
	)
	stack := newE2EStack(t, model, 100)
	stack.themes.themes["candle-shop"] = assistanttools.ThemeInfo{Name: "candle-shop", Revision: 1}

	recorder := stack.do(t, http.MethodPost, "/assistant/conversations", `{"title":"Revise help"}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	conv := decodeData[*assistantdomain.Conversation](t, recorder)

	send := func(text string) *assistantdomain.Proposal {
		recorder := stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(conv.ID)+"/messages", `{"text":"`+text+`"}`, map[string]string{"Prefer": "wait"})
		require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
		data := decodeData[struct {
			Proposal *assistantdomain.Proposal `json:"proposal"`
		}](t, recorder)
		require.NotNil(t, data.Proposal)
		assert.Equal(t, assistantdomain.ToolThemeRevise, data.Proposal.Kind)
		assert.Equal(t, assistantdomain.ProposalProposed, data.Proposal.State)
		return data.Proposal
	}

	proposal := send("make the header smaller")
	assert.Equal(t, "theme:candle-shop:rev1", proposal.Fingerprint)

	recorder = stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposal.ID)+"/confirm", "", map[string]string{"Prefer": "wait"})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	applied := decodeData[struct {
		Proposal *assistantdomain.Proposal `json:"proposal"`
	}](t, recorder).Proposal
	require.NotNil(t, applied)
	assert.Equal(t, assistantdomain.ProposalApplied, applied.State)
	assert.Equal(t, 2, stack.themes.themes["candle-shop"].Revision)
	assert.Contains(t, string(applied.Followups), "activate")

	recorder = stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposal.ID)+"/follow-up", `{"action":"undo"}`, nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	recorded := decodeData[*assistantdomain.Proposal](t, recorder)
	assert.Equal(t, "undo", recorded.Kind)
	assert.Equal(t, assistantdomain.ProposalApplied, recorded.State)
	assert.Equal(t, 3, stack.themes.themes["candle-shop"].Revision)

	proposal = send("warmer amber")
	assert.Equal(t, "theme:candle-shop:rev3", proposal.Fingerprint)

	recorder = stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposal.ID)+"/confirm", "", map[string]string{"Prefer": "wait"})
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	applied = decodeData[struct {
		Proposal *assistantdomain.Proposal `json:"proposal"`
	}](t, recorder).Proposal
	require.NotNil(t, applied)
	assert.Equal(t, assistantdomain.ProposalApplied, applied.State)
	assert.Equal(t, 4, stack.themes.themes["candle-shop"].Revision)

	recorder = stack.do(t, http.MethodPost, "/assistant/proposals/"+itoa(proposal.ID)+"/follow-up", `{"action":"activate"}`, nil)
	require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())
	recorded = decodeData[*assistantdomain.Proposal](t, recorder)
	assert.Equal(t, "followup", recorded.Kind)
	assert.Equal(t, assistantdomain.ProposalApplied, recorded.State)
	assert.Equal(t, "candle-shop", stack.themes.active)
}

func TestAssistantSecondActiveTurnRefused(t *testing.T) {
	release := make(chan struct{})
	model := assistanttestutil.NewScriptedModel(
		assistanttestutil.NewBlockingStep(release, "blocked answer"),
		assistanttestutil.NewStep("blocked answer"),
	)
	stack := newE2EStack(t, model, 100)

	recorder := stack.do(t, http.MethodPost, "/assistant/conversations", `{"title":"Chat"}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	conv := decodeData[*assistantdomain.Conversation](t, recorder)

	recorder = stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(conv.ID)+"/messages", `{"text":"slow one"}`, nil)
	require.Equal(t, http.StatusAccepted, recorder.Code, recorder.Body.String())

	recorder = stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(conv.ID)+"/messages", `{"text":"second"}`, nil)
	require.Equal(t, http.StatusConflict, recorder.Code, recorder.Body.String())
	assert.Contains(t, recorder.Body.String(), "turn_in_progress")

	close(release)
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		recorder = stack.do(t, http.MethodGet, "/assistant/conversations/"+itoa(conv.ID), "", nil)
		detail := decodeData[*assistantdomain.ConversationDetail](t, recorder)
		done := false
		for _, msg := range detail.Messages {
			if msg.Role == assistantdomain.RoleAssistant && msg.State == assistantdomain.MessageStateComplete {
				done = true
			}
		}
		if done {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatal("blocked turn never completed")
}

func TestAssistantSendLimiter(t *testing.T) {
	model := assistanttestutil.NewScriptedModel(
		assistanttestutil.NewStep("one"),
		assistanttestutil.NewStep("two"),
		assistanttestutil.NewStep("three"),
		assistanttestutil.NewStep("four"),
	)
	stack := newE2EStack(t, model, 2)

	recorder := stack.do(t, http.MethodPost, "/assistant/conversations", `{"title":"Chat"}`, nil)
	require.Equal(t, http.StatusCreated, recorder.Code, recorder.Body.String())
	conv := decodeData[*assistantdomain.Conversation](t, recorder)

	statuses := make([]int, 0, 3)
	for range 3 {
		recorder = stack.do(t, http.MethodPost, "/assistant/conversations/"+itoa(conv.ID)+"/messages", `{"text":"hi"}`, map[string]string{"Prefer": "wait"})
		statuses = append(statuses, recorder.Code)
	}
	assert.Equal(t, []int{http.StatusOK, http.StatusOK, http.StatusTooManyRequests}, statuses)
	assert.Contains(t, recorder.Body.String(), "rate_limited")
}

func itoa(id int64) string {
	return strconv.FormatInt(id, 10)
}
