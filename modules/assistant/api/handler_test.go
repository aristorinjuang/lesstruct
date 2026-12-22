package api_test

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/assistant/api"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubService implements api.Service with per-method func fields.
type stubService struct {
	statusFn       func() (assistantdomain.Status, error)
	createConvFn   func(title string) (*assistantdomain.Conversation, error)
	listConvFn     func() ([]*assistantdomain.Conversation, error)
	getConvFn      func(id int64) (*assistantdomain.ConversationDetail, error)
	getConvBefore  int64
	updateConvFn   func(id int64, title string, status string) (*assistantdomain.Conversation, error)
	deleteConvFn   func(id int64) error
	startTurnFn    func(convID int64, text string) (*assistantdomain.Message, *assistantdomain.Message, bool, error)
	runTurnFn      func(convID int64, msgID int64) error
	stopTurnFn     func(msgID int64) error
	failMsgFn      func(convID int64, msgID int64) error
	revertPropFn   func(propID int64) (*assistantdomain.Proposal, error)
	eventsAfterFn  func(convID int64, afterSeq int64) ([]*assistantdomain.Event, error)
	getProposalFn  func(id int64) (*assistantdomain.Proposal, error)
	listPropsFn    func(convID int64, states []string) ([]*assistantdomain.Proposal, error)
	confirmFn      func(id int64) (*assistantdomain.Proposal, error)
	runProposalFn  func(id int64) (*assistantdomain.Proposal, error)
	rejectFn       func(id int64) (*assistantdomain.Proposal, error)
	prepareRetryFn func(id int64) (*assistantdomain.Proposal, error)
	revertRetryFn  func(id int64) (*assistantdomain.Proposal, error)
	followUpFn     func(id int64, action string) (*assistantdomain.Proposal, error)
	getBriefFn     func() (assistantdomain.SiteBrief, bool, error)
	updateBriefFn  func(brief assistantdomain.SiteBrief) (assistantdomain.SiteBrief, error)
}

func (s *stubService) Status(context.Context, assistantdomain.Actor) (assistantdomain.Status, error) {
	return s.statusFn()
}
func (s *stubService) CreateConversation(_ context.Context, _ assistantdomain.Actor, title string) (*assistantdomain.Conversation, error) {
	return s.createConvFn(title)
}
func (s *stubService) ListConversations(context.Context, assistantdomain.Actor) ([]*assistantdomain.Conversation, error) {
	return s.listConvFn()
}
func (s *stubService) GetConversation(_ context.Context, _ assistantdomain.Actor, id int64, beforeID int64) (*assistantdomain.ConversationDetail, error) {
	s.getConvBefore = beforeID
	return s.getConvFn(id)
}
func (s *stubService) UpdateConversation(_ context.Context, _ assistantdomain.Actor, id int64, title string, status string) (*assistantdomain.Conversation, error) {
	return s.updateConvFn(id, title, status)
}
func (s *stubService) DeleteConversation(_ context.Context, _ assistantdomain.Actor, id int64) error {
	return s.deleteConvFn(id)
}
func (s *stubService) StartTurn(_ context.Context, _ assistantdomain.Actor, convID int64, text string, _ string, _ string) (*assistantdomain.Message, *assistantdomain.Message, bool, error) {
	return s.startTurnFn(convID, text)
}
func (s *stubService) RunTurn(_ context.Context, _ assistantdomain.Actor, convID int64, msgID int64) error {
	return s.runTurnFn(convID, msgID)
}
func (s *stubService) StopTurn(_ context.Context, _ assistantdomain.Actor, msgID int64) error {
	return s.stopTurnFn(msgID)
}
func (s *stubService) FailAssistantMessage(_ context.Context, _ assistantdomain.Actor, convID int64, msgID int64, _ string, _ string) error {
	return s.failMsgFn(convID, msgID)
}
func (s *stubService) RevertProposalToProposed(_ context.Context, _ assistantdomain.Actor, propID int64) (*assistantdomain.Proposal, error) {
	return s.revertPropFn(propID)
}
func (s *stubService) EventsAfter(_ context.Context, _ assistantdomain.Actor, convID int64, afterSeq int64) ([]*assistantdomain.Event, error) {
	return s.eventsAfterFn(convID, afterSeq)
}
func (s *stubService) GetProposal(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.getProposalFn(id)
}
func (s *stubService) ListProposals(_ context.Context, _ assistantdomain.Actor, convID int64, states []string) ([]*assistantdomain.Proposal, error) {
	return s.listPropsFn(convID, states)
}
func (s *stubService) ConfirmProposal(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.confirmFn(id)
}
func (s *stubService) RunProposal(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.runProposalFn(id)
}
func (s *stubService) RejectProposal(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.rejectFn(id)
}
func (s *stubService) PrepareRetry(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.prepareRetryFn(id)
}
func (s *stubService) RevertRetryToFailed(_ context.Context, _ assistantdomain.Actor, id int64) (*assistantdomain.Proposal, error) {
	return s.revertRetryFn(id)
}
func (s *stubService) FollowUp(_ context.Context, _ assistantdomain.Actor, id int64, action string) (*assistantdomain.Proposal, error) {
	return s.followUpFn(id, action)
}
func (s *stubService) GetSiteBrief(context.Context) (assistantdomain.SiteBrief, bool, error) {
	return s.getBriefFn()
}
func (s *stubService) UpdateSiteBrief(_ context.Context, _ assistantdomain.Actor, brief assistantdomain.SiteBrief) (assistantdomain.SiteBrief, error) {
	return s.updateBriefFn(brief)
}

// stubAdmin is a role checker that only trusts "Admin".
type stubAdmin struct{}

func (stubAdmin) IsAdmin(name string) bool { return name == "Admin" }

// stubJobs records enqueued work.
type stubJobs struct {
	turns       int
	applies     int
	failedTurns int
	reverted    int
	turnErr     error
	applyErr    error
}

func (j *stubJobs) EnqueueTurn(context.Context, assistantdomain.Actor, int64, int64) (string, error) {
	j.turns++
	if j.turnErr != nil {
		return "", j.turnErr
	}
	return "turn-job", nil
}

func (j *stubJobs) EnqueueApply(context.Context, assistantdomain.Actor, int64) (string, error) {
	j.applies++
	if j.applyErr != nil {
		return "", j.applyErr
	}
	return "apply-job", nil
}

func withPrincipal(req *http.Request, id string, roles ...string) *http.Request {
	principal := kernel.Principal{ID: id, Username: "admin", Roles: roles}
	return req.WithContext(kernel.ContextWithPrincipal(req.Context(), principal))
}

func baseStub() *stubService {
	conv := &assistantdomain.Conversation{ID: 5, OwnerID: 1, Title: "Chat", Status: assistantdomain.ConversationActive, LastSeq: 2}
	assistant := &assistantdomain.Message{ID: 9, ConversationID: 5, Role: assistantdomain.RoleAssistant, State: assistantdomain.MessageStatePending}
	owner := &assistantdomain.Message{ID: 8, ConversationID: 5, Role: assistantdomain.RoleOwner, Text: "hi", State: assistantdomain.MessageStateComplete}
	proposal := &assistantdomain.Proposal{ID: 3, ConversationID: 5, Kind: "theme.generate", State: assistantdomain.ProposalProposed}
	return &stubService{
		statusFn: func() (assistantdomain.Status, error) {
			return assistantdomain.Status{Enabled: true}, nil
		},
		createConvFn: func(title string) (*assistantdomain.Conversation, error) { return conv, nil },
		listConvFn:   func() ([]*assistantdomain.Conversation, error) { return []*assistantdomain.Conversation{conv}, nil },
		getConvFn: func(id int64) (*assistantdomain.ConversationDetail, error) {
			return &assistantdomain.ConversationDetail{
				Conversation: conv,
				Messages:     []*assistantdomain.Message{owner, assistant},
				Proposals:    []*assistantdomain.Proposal{proposal},
				LastSeq:      2,
			}, nil
		},
		updateConvFn: func(id int64, title string, status string) (*assistantdomain.Conversation, error) {
			return conv, nil
		},
		deleteConvFn: func(id int64) error { return nil },
		startTurnFn: func(convID int64, text string) (*assistantdomain.Message, *assistantdomain.Message, bool, error) {
			return assistant, owner, true, nil
		},
		runTurnFn:  func(convID int64, msgID int64) error { return nil },
		stopTurnFn: func(msgID int64) error { return nil },
		failMsgFn: func(convID int64, msgID int64) error {
			return nil
		},
		revertPropFn: func(propID int64) (*assistantdomain.Proposal, error) { return proposal, nil },
		eventsAfterFn: func(convID int64, afterSeq int64) ([]*assistantdomain.Event, error) {
			return []*assistantdomain.Event{{Seq: 1, ConversationID: 5, Type: assistantdomain.EventMessageUpserted, Payload: json.RawMessage(`{"id":8}`)}}, nil
		},
		getProposalFn: func(id int64) (*assistantdomain.Proposal, error) { return proposal, nil },
		listPropsFn: func(convID int64, states []string) ([]*assistantdomain.Proposal, error) {
			return []*assistantdomain.Proposal{proposal}, nil
		},
		confirmFn:     func(id int64) (*assistantdomain.Proposal, error) { return proposal, nil },
		runProposalFn: func(id int64) (*assistantdomain.Proposal, error) { return proposal, nil },
		rejectFn:      func(id int64) (*assistantdomain.Proposal, error) { return proposal, nil },
		prepareRetryFn: func(id int64) (*assistantdomain.Proposal, error) {
			return &assistantdomain.Proposal{ID: id, ConversationID: 5, Kind: "theme.generate", State: assistantdomain.ProposalApplying}, nil
		},
		revertRetryFn: func(id int64) (*assistantdomain.Proposal, error) {
			return &assistantdomain.Proposal{ID: id, ConversationID: 5, Kind: "theme.generate", State: assistantdomain.ProposalFailed}, nil
		},
		followUpFn:    func(id int64, action string) (*assistantdomain.Proposal, error) { return proposal, nil },
		getBriefFn:    func() (assistantdomain.SiteBrief, bool, error) { return assistantdomain.SiteBrief{}, false, nil },
		updateBriefFn: func(brief assistantdomain.SiteBrief) (assistantdomain.SiteBrief, error) { return brief, nil },
	}
}

func newRouter(handler *api.AssistantHandler) *chi.Mux {
	router := chi.NewRouter()
	router.Group(func(r chi.Router) {
		r.Use(handler.RequireAdmin)
		r.Get("/assistant", handler.GetStatus)
		r.Post("/assistant/conversations", handler.CreateConversation)
		r.Get("/assistant/conversations/{id}", handler.GetConversation)
		r.Patch("/assistant/conversations/{id}", handler.UpdateConversation)
		r.Delete("/assistant/conversations/{id}", handler.DeleteConversation)
		r.Post("/assistant/conversations/{id}/messages", handler.SendMessage)
		r.Get("/assistant/conversations/{id}/messages", handler.ListMessages)
		r.Get("/assistant/conversations/{id}/events", handler.StreamEvents)
		r.Post("/assistant/messages/{id}/stop", handler.StopMessage)
		r.Get("/assistant/proposals", handler.ListProposals)
		r.Get("/assistant/proposals/{id}", handler.GetProposal)
		r.Post("/assistant/proposals/{id}/confirm", handler.ConfirmProposal)
		r.Post("/assistant/proposals/{id}/reject", handler.RejectProposal)
		r.Post("/assistant/proposals/{id}/follow-up", handler.FollowUp)
		r.Get("/assistant/site-brief", handler.GetSiteBrief)
		r.Put("/assistant/site-brief", handler.UpdateSiteBrief)
	})
	return router
}

func serve(router http.Handler, req *http.Request) *httptest.ResponseRecorder {
	recorder := httptest.NewRecorder()
	router.ServeHTTP(recorder, req)
	return recorder
}

func TestAssistantHandlerRoutes(t *testing.T) {
	tests := []struct {
		name       string
		setup      func(stub *stubService, jobs *stubJobs)
		method     string
		path       string
		body       string
		headers    map[string]string
		role       string
		wantStatus int
		wantCode   string
		check      func(t *testing.T, body string, jobs *stubJobs)
	}{
		{
			name:       "success - status",
			method:     http.MethodGet,
			path:       "/assistant",
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
		{
			name:       "error - non admin refused",
			method:     http.MethodGet,
			path:       "/assistant",
			role:       "Contributor",
			wantStatus: http.StatusForbidden,
			wantCode:   "forbidden",
		},
		{
			name:       "success - create conversation",
			method:     http.MethodPost,
			path:       "/assistant/conversations",
			body:       `{"title":"Hello"}`,
			role:       "Admin",
			wantStatus: http.StatusCreated,
		},
		{
			name:       "success - send async enqueues job",
			method:     http.MethodPost,
			path:       "/assistant/conversations/5/messages",
			body:       `{"text":"make a theme"}`,
			role:       "Admin",
			wantStatus: http.StatusAccepted,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, "turn-job")
			},
		},
		{
			name:       "success - send prefer wait runs turn inline",
			method:     http.MethodPost,
			path:       "/assistant/conversations/5/messages",
			body:       `{"text":"make a theme"}`,
			headers:    map[string]string{"Prefer": "wait"},
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
		{
			name: "error - turn in progress maps to 409",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.startTurnFn = func(convID int64, text string) (*assistantdomain.Message, *assistantdomain.Message, bool, error) {
					return nil, nil, false, assistantdomain.ErrTurnInProgress
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/conversations/5/messages",
			body:       `{"text":"again"}`,
			role:       "Admin",
			wantStatus: http.StatusConflict,
			wantCode:   "turn_in_progress",
		},
		{
			name:       "success - confirm async enqueues apply",
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			role:       "Admin",
			wantStatus: http.StatusAccepted,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, "apply-job")
			},
		},
		{
			name: "error - enqueue turn failure fails the pending message",
			setup: func(stub *stubService, jobs *stubJobs) {
				jobs.turnErr = errors.New("queue down")
				stub.failMsgFn = func(convID int64, msgID int64) error {
					jobs.failedTurns++
					assert.Equal(t, int64(5), convID)
					assert.Equal(t, int64(9), msgID)
					return nil
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/conversations/5/messages",
			body:       `{"text":"make a theme"}`,
			role:       "Admin",
			wantStatus: http.StatusInternalServerError,
			check: func(t *testing.T, _ string, jobs *stubJobs) {
				assert.Equal(t, 1, jobs.failedTurns)
			},
		},
		{
			name: "error - enqueue apply failure reverts the proposal",
			setup: func(stub *stubService, jobs *stubJobs) {
				jobs.applyErr = errors.New("queue down")
				stub.revertPropFn = func(propID int64) (*assistantdomain.Proposal, error) {
					jobs.reverted++
					assert.Equal(t, int64(3), propID)
					return &assistantdomain.Proposal{ID: propID, State: assistantdomain.ProposalProposed}, nil
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			role:       "Admin",
			wantStatus: http.StatusInternalServerError,
			check: func(t *testing.T, _ string, jobs *stubJobs) {
				assert.Equal(t, 1, jobs.reverted)
			},
		},
		{
			name:       "success - confirm prefer wait runs apply",
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			headers:    map[string]string{"Prefer": "wait"},
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
		{
			name: "error - stale proposal maps to 409",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.confirmFn = func(id int64) (*assistantdomain.Proposal, error) {
					return nil, assistantdomain.ErrStaleProposal
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			role:       "Admin",
			wantStatus: http.StatusConflict,
			wantCode:   "stale_proposal",
		},
		{
			name: "error - repeat confirm maps proposal_not_pending to 409",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.confirmFn = func(id int64) (*assistantdomain.Proposal, error) {
					return nil, assistantdomain.ErrProposalNotPending
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			role:       "Admin",
			wantStatus: http.StatusConflict,
			wantCode:   "proposal_not_pending",
		},
		{
			name: "error - theme active maps to 409",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.followUpFn = func(id int64, action string) (*assistantdomain.Proposal, error) {
					return nil, assistantdomain.ErrThemeActive
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"undo"}`,
			role:       "Admin",
			wantStatus: http.StatusConflict,
			wantCode:   "theme_active",
		},
		{
			name: "error - undo validation message reaches the owner",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.followUpFn = func(id int64, action string) (*assistantdomain.Proposal, error) {
					return nil, &assistantdomain.ValidationError{Message: "that revision is no longer kept"}
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"undo"}`,
			role:       "Admin",
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, "that revision is no longer kept")
				assert.NotContains(t, body, "Invalid request")
			},
		},
		{
			name:       "success - follow up",
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"activate"}`,
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
		{
			name:       "success - retry enqueues apply",
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"retry"}`,
			role:       "Admin",
			wantStatus: http.StatusAccepted,
			check: func(t *testing.T, body string, jobs *stubJobs) {
				assert.Contains(t, body, "apply-job")
				assert.Equal(t, 1, jobs.applies)
			},
		},
		{
			name:       "success - retry prefer wait runs apply",
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"retry"}`,
			headers:    map[string]string{"Prefer": "wait"},
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, _ string, jobs *stubJobs) {
				assert.Equal(t, 0, jobs.applies)
			},
		},
		{
			name: "error - retry enqueue failure reverts to failed",
			setup: func(stub *stubService, jobs *stubJobs) {
				jobs.applyErr = errors.New("queue down")
				stub.revertRetryFn = func(id int64) (*assistantdomain.Proposal, error) {
					jobs.reverted++
					assert.Equal(t, int64(3), id)
					return &assistantdomain.Proposal{ID: id, State: assistantdomain.ProposalFailed}, nil
				}
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"retry"}`,
			role:       "Admin",
			wantStatus: http.StatusInternalServerError,
			check: func(t *testing.T, _ string, jobs *stubJobs) {
				assert.Equal(t, 1, jobs.reverted)
			},
		},
		{
			name:       "success - stop message",
			method:     http.MethodPost,
			path:       "/assistant/messages/9/stop",
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
		{
			name:       "success - site brief roundtrip",
			method:     http.MethodPut,
			path:       "/assistant/site-brief",
			body:       `{"business":"Candles"}`,
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, "Candles")
			},
		},
		{
			name:       "success - empty site brief clears and answers exists false",
			method:     http.MethodPut,
			path:       "/assistant/site-brief",
			body:       `{}`,
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, `"exists":false`)
			},
		},
		{
			name: "success - get stored empty brief answers exists false",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.getBriefFn = func() (assistantdomain.SiteBrief, bool, error) {
					return assistantdomain.SiteBrief{}, false, nil
				}
			},
			method:     http.MethodGet,
			path:       "/assistant/site-brief",
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, `"exists":false`)
			},
		},
		{
			name: "success - get stored non-empty brief answers exists true",
			setup: func(stub *stubService, _ *stubJobs) {
				stub.getBriefFn = func() (assistantdomain.SiteBrief, bool, error) {
					return assistantdomain.SiteBrief{Business: "Candles"}, true, nil
				}
			},
			method:     http.MethodGet,
			path:       "/assistant/site-brief",
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, `"exists":true`)
				assert.Contains(t, body, "Candles")
			},
		},
		{
			name:       "error - site brief unknown field refused",
			method:     http.MethodPut,
			path:       "/assistant/site-brief",
			body:       `{"bogus":"x"}`,
			role:       "Admin",
			wantStatus: http.StatusBadRequest,
			wantCode:   "invalid_request",
		},
		{
			name:       "success - list messages polling",
			method:     http.MethodGet,
			path:       "/assistant/conversations/5/messages?after=0",
			role:       "Admin",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, _ *stubJobs) {
				assert.Contains(t, body, "lastSeq")
			},
		},
		{
			name:       "success - list proposals",
			method:     http.MethodGet,
			path:       "/assistant/proposals?state=proposed",
			role:       "Admin",
			wantStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := baseStub()
			jobsStub := &stubJobs{}
			if tt.setup != nil {
				tt.setup(stub, jobsStub)
			}
			handler := api.NewAssistantHandler(stub,
				api.WithIsAdmin(stubAdmin{}),
				api.WithJobEnqueuer(jobsStub),
			)
			router := newRouter(handler)
			var bodyReader *strings.Reader
			if tt.body != "" {
				bodyReader = strings.NewReader(tt.body)
			} else {
				bodyReader = strings.NewReader("")
			}
			req := httptest.NewRequest(tt.method, tt.path, bodyReader)
			for key, value := range tt.headers {
				req.Header.Set(key, value)
			}
			req = withPrincipal(req, "1", tt.role)
			recorder := serve(router, req)
			assert.Equal(t, tt.wantStatus, recorder.Code, recorder.Body.String())
			if tt.wantCode != "" {
				assert.Contains(t, recorder.Body.String(), `"`+tt.wantCode+`"`)
			}
			if tt.check != nil {
				tt.check(t, recorder.Body.String(), jobsStub)
			}
		})
	}
}

func TestAssistantHandlerGetConversationBefore(t *testing.T) {
	tests := []struct {
		name       string
		path       string
		wantStatus int
		wantBefore int64
		wantErr    bool
	}{
		{
			name:       "success - before cursor passes through",
			path:       "/assistant/conversations/5?before=8",
			wantStatus: http.StatusOK,
			wantBefore: 8,
		},
		{
			name:       "success - no before defaults to newest page",
			path:       "/assistant/conversations/5",
			wantStatus: http.StatusOK,
			wantBefore: 0,
		},
		{
			name:       "error - invalid before refused",
			path:       "/assistant/conversations/5?before=-1",
			wantStatus: http.StatusBadRequest,
			wantErr:    true,
		},
		{
			name:       "error - non numeric before refused",
			path:       "/assistant/conversations/5?before=abc",
			wantStatus: http.StatusBadRequest,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := baseStub()
			stub.getConvFn = func(id int64) (*assistantdomain.ConversationDetail, error) {
				return &assistantdomain.ConversationDetail{
					Conversation: &assistantdomain.Conversation{ID: id, OwnerID: 1, Title: "Chat", Status: assistantdomain.ConversationActive},
					Messages:     []*assistantdomain.Message{},
					Proposals:    []*assistantdomain.Proposal{},
					HasMore:      true,
				}, nil
			}
			handler := api.NewAssistantHandler(stub, api.WithIsAdmin(stubAdmin{}))
			router := newRouter(handler)
			req := withPrincipal(httptest.NewRequest(http.MethodGet, tt.path, nil), "1", "Admin")
			recorder := serve(router, req)
			assert.Equal(t, tt.wantStatus, recorder.Code, recorder.Body.String())
			if tt.wantErr {
				assert.Contains(t, recorder.Body.String(), `"invalid_request"`)
				return
			}
			assert.Equal(t, tt.wantBefore, stub.getConvBefore)
			assert.Contains(t, recorder.Body.String(), `"hasMore":true`)
		})
	}
}

func TestAssistantHandlerListMessagesPollUsesDetailPage(t *testing.T) {
	tests := []struct {
		name        string
		total       int
		wantFirst   int64
		wantLast    int64
		wantCount   int
		wantHasMore bool
	}{
		{
			name:        "success - poll on a thread past one page returns only the newest page",
			total:       201,
			wantFirst:   2,
			wantLast:    201,
			wantCount:   200,
			wantHasMore: true,
		},
		{
			name:        "success - poll on a short thread returns every message and no earlier page",
			total:       3,
			wantFirst:   1,
			wantLast:    3,
			wantCount:   3,
			wantHasMore: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			all := make([]*assistantdomain.Message, 0, tt.total)
			for i := 1; i <= tt.total; i++ {
				all = append(all, &assistantdomain.Message{
					ID:             int64(i),
					ConversationID: 5,
					Role:           assistantdomain.RoleOwner,
					State:          assistantdomain.MessageStateComplete,
				})
			}
			pageStart := max(tt.total-tt.wantCount, 0)
			stub := baseStub()
			stub.getConvFn = func(id int64) (*assistantdomain.ConversationDetail, error) {
				return &assistantdomain.ConversationDetail{
					Conversation: &assistantdomain.Conversation{ID: id, OwnerID: 1, Title: "Chat", Status: assistantdomain.ConversationActive},
					Messages:     all[pageStart:],
					Proposals:    []*assistantdomain.Proposal{},
					LastSeq:      7,
					HasMore:      tt.wantHasMore,
				}, nil
			}
			handler := api.NewAssistantHandler(stub, api.WithIsAdmin(stubAdmin{}))
			router := newRouter(handler)
			req := withPrincipal(httptest.NewRequest(http.MethodGet, "/assistant/conversations/5/messages?after=0", nil), "1", "Admin")
			recorder := serve(router, req)
			require.Equal(t, http.StatusOK, recorder.Code, recorder.Body.String())

			var envelope struct {
				Data struct {
					Messages []struct {
						ID int64 `json:"id"`
					} `json:"messages"`
					HasMore bool  `json:"hasMore"`
					LastSeq int64 `json:"lastSeq"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(recorder.Body.Bytes(), &envelope))
			gotIDs := make([]int64, 0, len(envelope.Data.Messages))
			for _, message := range envelope.Data.Messages {
				gotIDs = append(gotIDs, message.ID)
			}
			wantIDs := make([]int64, 0, tt.wantCount)
			for id := tt.wantFirst; id <= tt.wantLast; id++ {
				wantIDs = append(wantIDs, id)
			}
			assert.Equal(t, wantIDs, gotIDs)
			assert.Equal(t, tt.wantHasMore, envelope.Data.HasMore)
			assert.Equal(t, int64(7), envelope.Data.LastSeq)
		})
	}
}

func TestAssistantHandlerMissingPrincipal(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus int
	}{
		{
			name:       "error - no principal refused",
			wantStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewAssistantHandler(baseStub(), api.WithIsAdmin(stubAdmin{}))
			router := newRouter(handler)
			req := httptest.NewRequest(http.MethodGet, "/assistant", nil)
			recorder := serve(router, req)
			assert.Equal(t, tt.wantStatus, recorder.Code)
		})
	}
}

func TestAssistantStreamReplayAndDeadline(t *testing.T) {
	tests := []struct {
		name       string
		after      string
		wantStatus int
		check      func(t *testing.T, body string, deadlines []time.Time)
	}{
		{
			name:       "success - replays after seq and clears deadline",
			after:      "0",
			wantStatus: http.StatusOK,
			check: func(t *testing.T, body string, deadlines []time.Time) {
				assert.Contains(t, body, "event: hello")
				assert.Contains(t, body, "message.upserted")
				assert.Contains(t, body, ": heartbeat")
				require.NotEmpty(t, deadlines)
				assert.True(t, deadlines[0].IsZero(), "write deadline must be cleared")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewAssistantHandler(baseStub(),
				api.WithIsAdmin(stubAdmin{}),
				api.WithHub(api.NewHub()),
				api.WithStreamTiming(20*time.Millisecond, 150*time.Millisecond),
			)
			router := newRouter(handler)
			req := httptest.NewRequest(http.MethodGet, "/assistant/conversations/5/events?after="+tt.after, nil)
			req = withPrincipal(req, "1", "Admin")
			recorder := httptest.NewRecorder()
			var deadlines []time.Time
			// Wrap so the ResponseController can reach SetWriteDeadline
			// through Unwrap; the recorder itself has no deadline API.
			router.ServeHTTP(deadlineRecorder(recorder, &deadlines), req)
			assert.Equal(t, tt.wantStatus, recorder.Code)
			tt.check(t, recorder.Body.String(), deadlines)
		})
	}
}

func TestAssistantStreamReplaysStoredEventsOnTicker(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus int
	}{
		{
			name:       "success - stored event from another instance arrives without a hub event",
			wantStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := baseStub()
			calls := 0
			stub.eventsAfterFn = func(_ int64, afterSeq int64) ([]*assistantdomain.Event, error) {
				calls++
				if afterSeq == 0 {
					return []*assistantdomain.Event{{Seq: 1, ConversationID: 5, Type: assistantdomain.EventMessageUpserted, Payload: json.RawMessage(`{"id":8}`)}}, nil
				}
				if calls == 2 {
					return []*assistantdomain.Event{{Seq: 2, ConversationID: 5, Type: assistantdomain.EventMessageUpdated, Payload: json.RawMessage(`{"id":9,"state":"complete"}`)}}, nil
				}
				return nil, nil
			}
			handler := api.NewAssistantHandler(stub,
				api.WithIsAdmin(stubAdmin{}),
				api.WithHub(api.NewHub()),
				api.WithStreamTiming(time.Hour, 250*time.Millisecond),
				api.WithStreamReplayInterval(20*time.Millisecond),
			)
			router := newRouter(handler)
			req := httptest.NewRequest(http.MethodGet, "/assistant/conversations/5/events?after=0", nil)
			req = withPrincipal(req, "1", "Admin")
			recorder := httptest.NewRecorder()
			router.ServeHTTP(recorder, req)
			assert.Equal(t, tt.wantStatus, recorder.Code)
			body := recorder.Body.String()
			assert.Contains(t, body, "event: message.upserted")
			assert.Contains(t, body, `"state":"complete"`)
		})
	}
}

// flushHidingWriter mirrors the nocookie middleware wrapper: it
// embeds the ResponseWriter interface (so it does not implement
// http.Flusher) and forwards only through Unwrap.
type flushHidingWriter struct {
	http.ResponseWriter
}

func (w *flushHidingWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestAssistantStreamFlushesThroughUnwrap(t *testing.T) {
	tests := []struct {
		name     string
		check    func(t *testing.T, body string)
		wantCode int
	}{
		{
			name:     "success - hello reaches a real client through a flush-hiding wrapper",
			wantCode: http.StatusOK,
			check: func(t *testing.T, body string) {
				assert.Contains(t, body, "event: hello")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewAssistantHandler(baseStub(),
				api.WithIsAdmin(stubAdmin{}),
				api.WithHub(api.NewHub()),
				api.WithStreamTiming(time.Hour, 200*time.Millisecond),
			)
			router := newRouter(handler)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				router.ServeHTTP(&flushHidingWriter{ResponseWriter: w}, withPrincipal(r, "1", "Admin"))
			}))
			defer server.Close()

			ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/assistant/conversations/5/events?after=0", nil)
			require.NoError(t, err)
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, tt.wantCode, resp.StatusCode)

			// The hello must arrive while the stream is still open; a
			// buffered write would only appear at handler return.
			body := make([]byte, 64)
			n, readErr := resp.Body.Read(body)
			require.NoError(t, readErr)
			tt.check(t, string(body[:n]))
		})
	}
}

func TestAssistantStreamFollowsLiveAndEndsOnCancel(t *testing.T) {
	tests := []struct {
		name       string
		wantStatus int
	}{
		{
			name:       "success - live event follows replay and cancel ends the stream",
			wantStatus: http.StatusOK,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			hub := api.NewHub()
			handler := api.NewAssistantHandler(baseStub(),
				api.WithIsAdmin(stubAdmin{}),
				api.WithHub(hub),
				api.WithStreamTiming(time.Hour, time.Hour),
			)
			router := newRouter(handler)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				router.ServeHTTP(w, withPrincipal(r, "1", "Admin"))
			}))
			defer server.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/assistant/conversations/5/events?after=1", nil)
			require.NoError(t, err)
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, tt.wantStatus, resp.StatusCode)
			assert.Equal(t, "no", resp.Header.Get("X-Accel-Buffering"))

			lines := make(chan string)
			go func() {
				defer close(lines)
				reader := bufio.NewReader(resp.Body)
				for {
					line, readErr := reader.ReadString('\n')
					if line != "" {
						lines <- line
					}
					if readErr != nil {
						return
					}
				}
			}()
			readUntil := func(want string) {
				t.Helper()
				deadline := time.After(5 * time.Second)
				for {
					select {
					case line, ok := <-lines:
						if !ok {
							t.Fatalf("stream ended before %q arrived", want)
						}
						if strings.Contains(line, want) {
							return
						}
					case <-deadline:
						t.Fatalf("timed out waiting for %q", want)
					}
				}
			}
			readUntil("event: hello")
			hub.Publish(assistantdomain.Event{
				Seq:            42,
				ConversationID: 5,
				Type:           assistantdomain.EventMessageUpdated,
				Payload:        json.RawMessage(`{"id":9}`),
			})
			readUntil("event: message.updated")

			cancel()
			deadline := time.After(5 * time.Second)
			for {
				select {
				case _, ok := <-lines:
					if !ok {
						return
					}
				case <-deadline:
					t.Fatal("stream did not end after the client cancelled")
				}
			}
		})
	}
}

func TestAssistantStreamReplaysGapFromStore(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - seq gap replays missed events from the store",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := baseStub()
			calls := 0
			stub.eventsAfterFn = func(_ int64, after int64) ([]*assistantdomain.Event, error) {
				calls++
				if calls == 1 {
					// Initial replay: nothing stored yet.
					return []*assistantdomain.Event{}, nil
				}
				return []*assistantdomain.Event{
					{Seq: 2, ConversationID: 5, Type: assistantdomain.EventMessageDelta, Payload: json.RawMessage(`{"seq":2}`)},
					{Seq: 3, ConversationID: 5, Type: assistantdomain.EventProposalUpserted, Payload: json.RawMessage(`{"seq":3}`)},
				}, nil
			}
			hub := api.NewHub()
			handler := api.NewAssistantHandler(stub,
				api.WithIsAdmin(stubAdmin{}),
				api.WithHub(hub),
				api.WithStreamTiming(time.Hour, time.Hour),
			)
			router := newRouter(handler)
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				router.ServeHTTP(w, withPrincipal(r, "1", "Admin"))
			}))
			defer server.Close()

			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, server.URL+"/assistant/conversations/5/events?after=1", nil)
			require.NoError(t, err)
			resp, err := http.DefaultClient.Do(req)
			require.NoError(t, err)
			defer func() { _ = resp.Body.Close() }()
			require.Equal(t, http.StatusOK, resp.StatusCode)

			lines := make(chan string)
			go func() {
				defer close(lines)
				reader := bufio.NewReader(resp.Body)
				for {
					line, readErr := reader.ReadString('\n')
					if line != "" {
						lines <- line
					}
					if readErr != nil {
						return
					}
				}
			}()
			// Seq 2 is dropped by the hub buffer; only seq 3 arrives
			// live, so the handler must replay seq 2 from the store.
			hub.Publish(assistantdomain.Event{
				Seq:            3,
				ConversationID: 5,
				Type:           assistantdomain.EventProposalUpserted,
				Payload:        json.RawMessage(`{"seq":3}`),
			})
			var got []string
			deadline := time.After(5 * time.Second)
			for !slices.Contains(got, "id: 3") {
				select {
				case line, ok := <-lines:
					if !ok {
						t.Fatalf("stream ended before the gap replay arrived: %q", got)
					}
					got = append(got, strings.TrimSpace(line))
				case <-deadline:
					t.Fatalf("timed out waiting for the gap replay: %q", got)
				}
			}
			assert.Contains(t, got, "id: 2")
			assert.Contains(t, got, "event: message.delta")
			assert.Less(t, slices.Index(got, "id: 2"), slices.Index(got, "id: 3"))
			cancel()
		})
	}
}

// deadlineRecorder adapts a ResponseRecorder into a writer whose
// SetWriteDeadline records calls and forwards through Unwrap chains the
// ResponseController walks.
func deadlineRecorder(recorder *httptest.ResponseRecorder, deadlines *[]time.Time) http.ResponseWriter {
	return &deadlineCaptureWriter{ResponseWriter: recorder, deadlines: deadlines}
}

type deadlineCaptureWriter struct {
	http.ResponseWriter
	deadlines *[]time.Time
}

func (w *deadlineCaptureWriter) SetWriteDeadline(t time.Time) error {
	*w.deadlines = append(*w.deadlines, t)
	return nil
}

func (w *deadlineCaptureWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func TestAssistantHooksRefuse(t *testing.T) {
	tests := []struct {
		name       string
		hooks      api.Hooks
		method     string
		path       string
		body       string
		wantStatus int
	}{
		{
			name: "error - allow turn hook refuses",
			hooks: api.Hooks{
				AllowTurn: func(context.Context, assistantdomain.Actor) error {
					return errors.New("plan gate")
				},
			},
			method:     http.MethodPost,
			path:       "/assistant/conversations/5/messages",
			body:       `{"text":"hi"}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "error - allow confirm hook refuses",
			hooks: api.Hooks{
				AllowConfirm: func(context.Context, assistantdomain.Actor, assistantdomain.Proposal) error {
					return errors.New("plan gate")
				},
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/confirm",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "error - allow confirm hook refuses a retry",
			hooks: api.Hooks{
				AllowConfirm: func(context.Context, assistantdomain.Actor, assistantdomain.Proposal) error {
					return errors.New("plan gate")
				},
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"retry"}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "error - allow confirm hook refuses an activate follow-up",
			hooks: api.Hooks{
				AllowConfirm: func(context.Context, assistantdomain.Actor, assistantdomain.Proposal) error {
					return errors.New("plan gate")
				},
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"activate"}`,
			wantStatus: http.StatusInternalServerError,
		},
		{
			name: "error - allow confirm hook refuses an undo follow-up",
			hooks: api.Hooks{
				AllowConfirm: func(context.Context, assistantdomain.Actor, assistantdomain.Proposal) error {
					return errors.New("plan gate")
				},
			},
			method:     http.MethodPost,
			path:       "/assistant/proposals/3/follow-up",
			body:       `{"action":"undo"}`,
			wantStatus: http.StatusInternalServerError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewAssistantHandler(baseStub(),
				api.WithIsAdmin(stubAdmin{}),
				api.WithJobEnqueuer(&stubJobs{}),
				api.WithHooks(tt.hooks),
			)
			router := newRouter(handler)
			req := httptest.NewRequest(tt.method, tt.path, strings.NewReader(tt.body))
			req = withPrincipal(req, "1", "Admin")
			recorder := serve(router, req)
			assert.Equal(t, tt.wantStatus, recorder.Code, recorder.Body.String())
		})
	}
}
