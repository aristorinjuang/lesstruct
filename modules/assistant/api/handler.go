package api

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/go-chi/chi/v5"
)

const (
	// defaultStreamHeartbeat is the SSE comment interval.
	defaultStreamHeartbeat = 15 * time.Second
	// defaultStreamLifetime closes a stream after ten minutes so a proxy
	// never holds one connection for good; the client resumes by seq.
	defaultStreamLifetime = 10 * time.Minute
	// defaultStreamReplay is how often a live stream replays stored
	// events past its last sent seq, so events written by another
	// instance (whose hub never reaches this one) still arrive. The
	// hub delivers same-instance events at once; this tick only
	// bounds cross-instance delay, so it need not be tight — an idle
	// stream ticks it for the stream's whole lifetime.
	defaultStreamReplay = 5 * time.Second
)

// flushResponse flushes through the wrapper chain: the outermost
// writer (the nocookie middleware) does not implement http.Flusher,
// so a direct assertion would find nothing and small SSE writes would
// sit in the connection buffer. ResponseController walks Unwrap to
// the real connection.
func flushResponse(w http.ResponseWriter) {
	_ = http.NewResponseController(w).Flush()
}

func writeSSE(w http.ResponseWriter, seq int64, eventType string, payload []byte) bool {
	if _, err := fmt.Fprintf(w, "id: %d\nevent: %s\ndata: %s\n\n", seq, eventType, payload); err != nil {
		return false
	}
	flushResponse(w)
	return true
}

func principalID(principal kernel.Principal) (int, error) {
	userID, err := strconv.Atoi(principal.ID)
	if err != nil {
		return 0, fmt.Errorf("invalid principal ID %q: %w", principal.ID, kernel.ErrInvalidPrincipalID)
	}
	return userID, nil
}

func parsePathID(w http.ResponseWriter, r *http.Request, param string) (int64, bool) {
	raw := chi.URLParam(r, param)
	id, err := strconv.ParseInt(raw, 10, 64)
	if err != nil || id <= 0 {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid "+param+" id", nil)
		return 0, false
	}
	return id, true
}

// Option configures an AssistantHandler.
type Option func(*AssistantHandler)

// WithJobEnqueuer attaches the background job enqueuer.
func WithJobEnqueuer(enqueuer JobEnqueuer) Option {
	return func(h *AssistantHandler) {
		h.jobs = enqueuer
	}
}

// WithIsAdmin attaches the admin role seam.
func WithIsAdmin(isAdmin IsAdmin) Option {
	return func(h *AssistantHandler) {
		h.isAdmin = isAdmin
	}
}

// WithHub attaches the live event hub.
func WithHub(hub *Hub) Option {
	return func(h *AssistantHandler) {
		h.hub = hub
	}
}

// WithHooks attaches the host gates.
func WithHooks(hooks Hooks) Option {
	return func(h *AssistantHandler) {
		h.hooks = hooks
	}
}

// WithLogger attaches the error logger.
func WithLogger(logger kernel.Logger) Option {
	return func(h *AssistantHandler) {
		h.logger = logger
	}
}

// WithStreamTiming sets the SSE heartbeat interval and maximum stream
// lifetime. Tests shorten both.
func WithStreamTiming(heartbeat time.Duration, lifetime time.Duration) Option {
	return func(h *AssistantHandler) {
		if heartbeat > 0 {
			h.heartbeat = heartbeat
		}
		if lifetime > 0 {
			h.lifetime = lifetime
		}
	}
}

// WithStreamReplayInterval sets how often a live stream replays stored
// events past its last sent seq. Tests shorten it.
func WithStreamReplayInterval(interval time.Duration) Option {
	return func(h *AssistantHandler) {
		if interval > 0 {
			h.replay = interval
		}
	}
}

// AssistantHandler serves the assistant HTTP surface under
// /api/v1/assistant. Every route is admin-only (see RequireAdmin).
type AssistantHandler struct {
	service   Service
	jobs      JobEnqueuer
	isAdmin   IsAdmin
	hub       *Hub
	hooks     Hooks
	logger    kernel.Logger
	heartbeat time.Duration
	lifetime  time.Duration
	replay    time.Duration
}

func (h *AssistantHandler) handleError(w http.ResponseWriter, err error) {
	statusCode := http.StatusInternalServerError
	code := "internal_error"
	message := "An internal error occurred"
	var validationErr *assistantdomain.ValidationError
	switch {
	case errors.Is(err, kernel.ErrInvalidPrincipalID):
		statusCode = http.StatusUnauthorized
		code = "unauthorized"
		message = "Authentication required"
	case errors.Is(err, assistantdomain.ErrConversationNotFound):
		statusCode = http.StatusNotFound
		code = "conversation_not_found"
		message = "Conversation not found"
	case errors.Is(err, assistantdomain.ErrMessageNotFound):
		statusCode = http.StatusNotFound
		code = "message_not_found"
		message = "Message not found"
	case errors.Is(err, assistantdomain.ErrProposalNotFound):
		statusCode = http.StatusNotFound
		code = "proposal_not_found"
		message = "Proposal not found"
	case errors.Is(err, assistantdomain.ErrMessageTooLong):
		statusCode = http.StatusBadRequest
		code = "message_too_long"
		message = "Message is too long"
	case errors.Is(err, assistantdomain.ErrTurnInProgress):
		statusCode = http.StatusConflict
		code = "turn_in_progress"
		message = "A turn is already in progress"
	case errors.Is(err, assistantdomain.ErrProposalNotPending):
		statusCode = http.StatusConflict
		code = "proposal_not_pending"
		message = "Proposal is not pending"
	case errors.Is(err, assistantdomain.ErrStaleProposal):
		statusCode = http.StatusConflict
		code = "stale_proposal"
		message = "This proposal is stale — the site changed since it was prepared"
	case errors.Is(err, assistantdomain.ErrDailyTokenLimit):
		statusCode = http.StatusTooManyRequests
		code = "daily_token_limit"
		message = "Today's assistant token limit is spent"
	case errors.Is(err, assistantdomain.ErrThemeActive):
		statusCode = http.StatusConflict
		code = "theme_active"
		message = "Activate another theme first"
	case errors.As(err, &validationErr) && validationErr.Message != "":
		// ValidationError is the safe-to-show type by design: its
		// message names the fixable problem for the owner verbatim.
		statusCode = http.StatusBadRequest
		code = "invalid_request"
		message = validationErr.Message
	case errors.Is(err, assistantdomain.ErrInvalidRequest):
		statusCode = http.StatusBadRequest
		code = "invalid_request"
		message = "Invalid request"
	default:
		h.logError("assistant handler failed: %v", err)
	}
	httpx.Error(w, statusCode, code, message, nil)
}

func (h *AssistantHandler) logError(format string, args ...any) {
	if h.logger != nil {
		h.logger.Error(format, args...)
		return
	}
	kernel.DefaultLogger().Error(format, args...)
}

func (h *AssistantHandler) actor(w http.ResponseWriter, r *http.Request) (assistantdomain.Actor, bool) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Authentication required", nil)
		return assistantdomain.Actor{}, false
	}
	userID, err := principalID(principal)
	if err != nil {
		h.handleError(w, err)
		return assistantdomain.Actor{}, false
	}
	role := ""
	if len(principal.Roles) > 0 {
		role = principal.Roles[0]
	}
	return assistantdomain.Actor{
		UserID:   userID,
		Username: principal.Username,
		Role:     role,
	}, true
}

func (h *AssistantHandler) findProposalForMessage(
	ctx context.Context,
	actor assistantdomain.Actor,
	conversationID int64,
	messageID int64,
) *assistantdomain.Proposal {
	proposals, err := h.service.ListProposals(ctx, actor, conversationID, nil)
	if err != nil {
		return nil
	}
	for _, proposal := range proposals {
		if proposal.MessageID == messageID {
			return proposal
		}
	}
	return nil
}

func (h *AssistantHandler) findMessage(
	ctx context.Context,
	actor assistantdomain.Actor,
	conversationID int64,
	messageID int64,
) *assistantdomain.Message {
	detail, err := h.service.GetConversation(ctx, actor, conversationID, 0)
	if err != nil || detail == nil {
		return nil
	}
	for _, msg := range detail.Messages {
		if msg.ID == messageID {
			return msg
		}
	}
	return nil
}

// RequireAdmin refuses callers without a principal or without an admin
// role. Core's signed-in chain carries no admin check, so the module
// enforces it here through its IsAdmin seam.
func (h *AssistantHandler) RequireAdmin(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		principal, ok := kernel.PrincipalFromContext(r.Context())
		if !ok {
			httpx.Error(w, http.StatusUnauthorized, "unauthorized", "Authentication required", nil)
			return
		}
		if _, err := principalID(principal); err != nil {
			h.handleError(w, err)
			return
		}
		admin := false
		if h.isAdmin != nil {
			admin = slices.ContainsFunc(principal.Roles, h.isAdmin.IsAdmin)
		}
		if !admin {
			httpx.Error(w, http.StatusForbidden, "forbidden", "Admin role required", nil)
			return
		}
		next.ServeHTTP(w, r)
	})
}

// GetStatus serves GET /assistant.
func (h *AssistantHandler) GetStatus(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	status, err := h.service.Status(r.Context(), actor)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, status)
}

// ListConversations serves GET /assistant/conversations.
func (h *AssistantHandler) ListConversations(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convs, err := h.service.ListConversations(r.Context(), actor)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.SuccessList(w, convs, nil)
}

// CreateConversation serves POST /assistant/conversations.
func (h *AssistantHandler) CreateConversation(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	var req createConversationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	conv, err := h.service.CreateConversation(r.Context(), actor, req.Title)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.SendJSON(w, http.StatusCreated, httpx.Response{Data: conv})
}

// GetConversation serves GET /assistant/conversations/{id}. The optional
// before query parameter (a message ID) pages to earlier messages; the
// detail carries hasMore while an earlier page exists.
func (h *AssistantHandler) GetConversation(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	before := int64(0)
	if raw := r.URL.Query().Get("before"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil || parsed < 0 {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid before message id", nil)
			return
		}
		before = parsed
	}
	detail, err := h.service.GetConversation(r.Context(), actor, convID, before)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, detail)
}

// UpdateConversation serves PATCH /assistant/conversations/{id}.
func (h *AssistantHandler) UpdateConversation(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	var req updateConversationRequest
	if !decodeBody(w, r, &req) {
		return
	}
	title := ""
	if req.Title != nil {
		title = *req.Title
	}
	status := ""
	if req.Status != nil {
		status = *req.Status
	}
	conv, err := h.service.UpdateConversation(r.Context(), actor, convID, title, status)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, conv)
}

// DeleteConversation serves DELETE /assistant/conversations/{id}.
func (h *AssistantHandler) DeleteConversation(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	if err := h.service.DeleteConversation(r.Context(), actor, convID); err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, map[string]any{"deleted": true})
}

// SendMessage serves POST /assistant/conversations/{id}/messages. Without
// Prefer: wait it answers 202 after storing the turn and enqueuing the
// job; with it, the turn runs before the response.
func (h *AssistantHandler) SendMessage(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	var req sendMessageRequest
	if !decodeBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	if h.hooks.AllowTurn != nil {
		if err := h.hooks.AllowTurn(ctx, actor); err != nil {
			h.handleError(w, err)
			return
		}
	}
	assistant, owner, isNew, err := h.service.StartTurn(ctx, actor, convID, req.Text, req.pageContext(), req.ClientMessageID)
	if err != nil {
		h.handleError(w, err)
		return
	}
	if !isNew {
		httpx.Success(w, sendMessageResponse{Message: assistant, OwnerMessage: owner})
		return
	}
	if jobs.PrefersWait(r) {
		if runErr := h.service.RunTurn(ctx, actor, convID, assistant.ID); runErr != nil {
			// The failure is recorded on the message; surface the message.
			if refreshed := h.findMessage(ctx, actor, convID, assistant.ID); refreshed != nil {
				assistant = refreshed
			}
		} else if refreshed := h.findMessage(ctx, actor, convID, assistant.ID); refreshed != nil {
			assistant = refreshed
		}
		proposal := h.findProposalForMessage(ctx, actor, convID, assistant.ID)
		httpx.Success(w, sendMessageResponse{Message: assistant, OwnerMessage: owner, Proposal: proposal})
		return
	}
	if h.jobs == nil {
		if err := h.service.RunTurn(ctx, actor, convID, assistant.ID); err == nil {
			if refreshed := h.findMessage(ctx, actor, convID, assistant.ID); refreshed != nil {
				assistant = refreshed
			}
		}
		httpx.Success(w, sendMessageResponse{Message: assistant, OwnerMessage: owner})
		return
	}
	jobID, err := h.jobs.EnqueueTurn(ctx, actor, convID, assistant.ID)
	if err != nil {
		// The turn will never run; fail the pending message so the
		// conversation does not refuse later sends as turn_in_progress.
		_ = h.service.FailAssistantMessage(context.WithoutCancel(ctx), actor, convID, assistant.ID, assistantdomain.ErrorCodeTurnFailed, "The turn could not be queued. Please retry.")
		h.handleError(w, err)
		return
	}
	httpx.SendJSON(w, http.StatusAccepted, httpx.Response{
		Data: sendMessageResponse{Message: assistant, OwnerMessage: owner, JobID: jobID},
	})
}

// ListMessages serves the polling fallback
// GET /assistant/conversations/{id}/messages?after=<seq>.
func (h *AssistantHandler) ListMessages(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	after := int64(0)
	if raw := r.URL.Query().Get("after"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid after seq", nil)
			return
		}
		after = parsed
	}
	ctx := r.Context()
	detail, err := h.service.GetConversation(ctx, actor, convID, 0)
	if err != nil {
		h.handleError(w, err)
		return
	}
	// after is an event seq, not a message ID: it filters only the
	// events below. The messages are the detail's newest page
	// (hasMore as in GET /conversations/{id}), returned in full on
	// every poll regardless of after; that payload weight is
	// accepted.
	events, err := h.service.EventsAfter(ctx, actor, convID, after)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, map[string]any{
		"messages": detail.Messages,
		"events":   events,
		"lastSeq":  detail.LastSeq,
		"hasMore":  detail.HasMore,
	})
}

// StreamEvents serves GET /assistant/conversations/{id}/events: replay
// after Last-Event-ID or ?after=, then follow live.
func (h *AssistantHandler) StreamEvents(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	convID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	detail, err := h.service.GetConversation(ctx, actor, convID, 0)
	if err != nil {
		h.handleError(w, err)
		return
	}
	after := int64(0)
	rawAfter := r.Header.Get("Last-Event-ID")
	if rawAfter == "" {
		rawAfter = r.URL.Query().Get("after")
	}
	if rawAfter != "" {
		parsed, err := strconv.ParseInt(rawAfter, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid after seq", nil)
			return
		}
		after = parsed
	}
	hub := h.hub
	if hub == nil {
		hub = NewHub()
	}
	subscription, unsubscribe := hub.Subscribe(convID)
	defer unsubscribe()

	w.Header().Set("Content-Type", "text/event-stream")
	w.Header().Set("Cache-Control", "no-cache")
	w.Header().Set("X-Accel-Buffering", "no")
	// Clear the server write deadline for this request only; sites that
	// set SERVER_WRITE_TIMEOUT would otherwise cut the stream. Every
	// wrapper on the chain forwards Unwrap, and a refused call still
	// leaves a correct stored-event stream.
	_ = http.NewResponseController(w).SetWriteDeadline(time.Time{})

	lastSent := after
	hello := fmt.Appendf(nil, `{"lastSeq":%d}`, detail.LastSeq)
	if !writeSSE(w, lastSent, assistantdomain.EventHello, hello) {
		return
	}
	// replayStored writes every stored event after lastSent. It backs
	// the initial replay, the gap fill when the hub drops an event, and
	// the periodic replay that carries events written by another
	// instance (whose in-memory hub never reaches this one).
	replayStored := func() bool {
		replay, err := h.service.EventsAfter(ctx, actor, convID, lastSent)
		if err != nil {
			return true
		}
		for _, event := range replay {
			if event.Seq <= lastSent {
				continue
			}
			if !writeSSE(w, event.Seq, event.Type, event.Payload) {
				return false
			}
			lastSent = event.Seq
		}
		return true
	}
	if !replayStored() {
		return
	}
	heartbeat := time.NewTicker(h.heartbeat)
	defer heartbeat.Stop()
	replayTicker := time.NewTicker(h.replay)
	defer replayTicker.Stop()
	lifetime := time.NewTimer(h.lifetime)
	defer lifetime.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-lifetime.C:
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": heartbeat\n\n"); err != nil {
				return
			}
			flushResponse(w)
		case <-replayTicker.C:
			if !replayStored() {
				return
			}
		case event := <-subscription:
			if event.Seq <= lastSent {
				continue
			}
			if event.Seq > lastSent+1 {
				// The hub drops events once a subscriber's buffer
				// fills; replay the missed range from the store so
				// the final message/proposal update still arrives.
				if !replayStored() {
					return
				}
				if event.Seq <= lastSent {
					continue
				}
			}
			if !writeSSE(w, event.Seq, event.Type, event.Payload) {
				return
			}
			lastSent = event.Seq
		}
	}
}

// StopMessage serves POST /assistant/messages/{id}/stop.
func (h *AssistantHandler) StopMessage(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	messageID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	if err := h.service.StopTurn(r.Context(), actor, messageID); err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, map[string]any{"id": messageID, "state": assistantdomain.MessageStateStopped})
}

// ListProposals serves GET /assistant/proposals?state=&conversationId=.
func (h *AssistantHandler) ListProposals(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	var states []string
	if raw := r.URL.Query().Get("state"); raw != "" {
		for part := range strings.SplitSeq(raw, ",") {
			part = strings.TrimSpace(part)
			if part != "" {
				states = append(states, part)
			}
		}
	}
	conversationID := int64(0)
	if raw := r.URL.Query().Get("conversationId"); raw != "" {
		parsed, err := strconv.ParseInt(raw, 10, 64)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid conversationId", nil)
			return
		}
		conversationID = parsed
	}
	proposals, err := h.service.ListProposals(r.Context(), actor, conversationID, states)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.SuccessList(w, proposals, nil)
}

// GetProposal serves GET /assistant/proposals/{id}.
func (h *AssistantHandler) GetProposal(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	proposalID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	proposal, err := h.service.GetProposal(r.Context(), actor, proposalID)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, proposal)
}

// ConfirmProposal serves POST /assistant/proposals/{id}/confirm.
func (h *AssistantHandler) ConfirmProposal(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	proposalID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	ctx := r.Context()
	if h.hooks.AllowConfirm != nil {
		proposal, err := h.service.GetProposal(ctx, actor, proposalID)
		if err != nil {
			h.handleError(w, err)
			return
		}
		if err := h.hooks.AllowConfirm(ctx, actor, *proposal); err != nil {
			h.handleError(w, err)
			return
		}
	}
	proposal, err := h.service.ConfirmProposal(ctx, actor, proposalID)
	if err != nil {
		h.handleError(w, err)
		return
	}
	if jobs.PrefersWait(r) {
		ran, runErr := h.service.RunProposal(ctx, actor, proposalID)
		if runErr != nil {
			h.handleError(w, runErr)
			return
		}
		httpx.Success(w, confirmResponse{Proposal: ran})
		return
	}
	if h.jobs == nil {
		ran, runErr := h.service.RunProposal(ctx, actor, proposalID)
		if runErr != nil {
			h.handleError(w, runErr)
			return
		}
		httpx.Success(w, confirmResponse{Proposal: ran})
		return
	}
	jobID, err := h.jobs.EnqueueApply(ctx, actor, proposalID)
	if err != nil {
		// No job will apply it; put the proposal back to proposed so the
		// owner can confirm again instead of facing a stuck applying card.
		_, _ = h.service.RevertProposalToProposed(context.WithoutCancel(ctx), actor, proposalID)
		h.handleError(w, err)
		return
	}
	httpx.SendJSON(w, http.StatusAccepted, httpx.Response{
		Data: confirmResponse{Proposal: proposal, JobID: jobID},
	})
}

// RejectProposal serves POST /assistant/proposals/{id}/reject.
func (h *AssistantHandler) RejectProposal(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	proposalID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	proposal, err := h.service.RejectProposal(r.Context(), actor, proposalID)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, proposal)
}

// FollowUp serves POST /assistant/proposals/{id}/follow-up. A retry is a
// re-apply, so like a confirm it moves the proposal to applying and
// enqueues the job instead of running a possibly minute-long generation
// inline on the request; Prefer: wait runs it before answering.
func (h *AssistantHandler) FollowUp(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	proposalID, ok := parsePathID(w, r, "id")
	if !ok {
		return
	}
	var req followUpRequest
	if !decodeBody(w, r, &req) {
		return
	}
	ctx := r.Context()
	if req.Action == assistantdomain.FollowUpRetry {
		// A retry is a re-apply that can spend a model call, so the
		// confirm gate covers it too: check before PrepareRetry moves
		// the proposal to applying.
		if h.hooks.AllowConfirm != nil {
			current, err := h.service.GetProposal(ctx, actor, proposalID)
			if err != nil {
				h.handleError(w, err)
				return
			}
			if err := h.hooks.AllowConfirm(ctx, actor, *current); err != nil {
				h.handleError(w, err)
				return
			}
		}
		proposal, err := h.service.PrepareRetry(ctx, actor, proposalID)
		if err != nil {
			h.handleError(w, err)
			return
		}
		if jobs.PrefersWait(r) || h.jobs == nil {
			ran, runErr := h.service.RunProposal(ctx, actor, proposalID)
			if runErr != nil {
				h.handleError(w, runErr)
				return
			}
			httpx.Success(w, ran)
			return
		}
		jobID, err := h.jobs.EnqueueApply(ctx, actor, proposalID)
		if err != nil {
			_, _ = h.service.RevertRetryToFailed(context.WithoutCancel(ctx), actor, proposalID)
			h.handleError(w, err)
			return
		}
		httpx.SendJSON(w, http.StatusAccepted, httpx.Response{
			Data: confirmResponse{Proposal: proposal, JobID: jobID},
		})
		return
	}
	// Activate and undo change the site on the owner's click, so the
	// confirm gate covers them exactly like a confirm or a retry.
	if h.hooks.AllowConfirm != nil {
		current, err := h.service.GetProposal(ctx, actor, proposalID)
		if err != nil {
			h.handleError(w, err)
			return
		}
		if err := h.hooks.AllowConfirm(ctx, actor, *current); err != nil {
			h.handleError(w, err)
			return
		}
	}
	proposal, err := h.service.FollowUp(ctx, actor, proposalID, req.Action)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, proposal)
}

// GetSiteBrief serves GET /assistant/site-brief.
func (h *AssistantHandler) GetSiteBrief(w http.ResponseWriter, r *http.Request) {
	if _, ok := h.actor(w, r); !ok {
		return
	}
	brief, exists, err := h.service.GetSiteBrief(r.Context())
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, briefResponse{Exists: exists, Brief: brief})
}

// UpdateSiteBrief serves PUT /assistant/site-brief.
func (h *AssistantHandler) UpdateSiteBrief(w http.ResponseWriter, r *http.Request) {
	actor, ok := h.actor(w, r)
	if !ok {
		return
	}
	var brief assistantdomain.SiteBrief
	if !decodeStrictBody(w, r, &brief) {
		return
	}
	updated, err := h.service.UpdateSiteBrief(r.Context(), actor, brief)
	if err != nil {
		h.handleError(w, err)
		return
	}
	httpx.Success(w, briefResponse{Exists: !updated.IsZero(), Brief: updated})
}

// NewAssistantHandler constructs an AssistantHandler. Without options the
// handler runs turns and applies inline instead of enqueueing jobs.
func NewAssistantHandler(
	service Service,
	opts ...Option,
) *AssistantHandler {
	handler := &AssistantHandler{
		service:   service,
		logger:    kernel.DefaultLogger(),
		heartbeat: defaultStreamHeartbeat,
		lifetime:  defaultStreamLifetime,
		replay:    defaultStreamReplay,
	}
	for _, opt := range opts {
		opt(handler)
	}
	if handler.logger == nil {
		handler.logger = kernel.DefaultLogger()
	}
	return handler
}
