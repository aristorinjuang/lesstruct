package assistant

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
)

const (
	// partialSaveInterval throttles how often streamed partial text is
	// persisted to the assistant message.
	partialSaveInterval = 300 * time.Millisecond
	// errorMessageMaxChars caps a stored failure reason.
	errorMessageMaxChars = 500
	// jobStageWorking is the apply stage reported while a change runs.
	jobStageWorking = "working"
	// applyFailedMessage is the generic owner-visible apply failure.
	applyFailedMessage = "The change could not be applied. Please try again."
	// derivedTitleRunes caps a conversation title derived from its
	// first owner message.
	derivedTitleRunes = 48
)

func runeLength(text string) int {
	return utf8.RuneCountInString(text)
}

func truncateRunes(text string, max int) string {
	if runeLength(text) <= max {
		return text
	}
	runes := []rune(text)
	return string(runes[:max])
}

func marshalPayload(payload any) json.RawMessage {
	raw, _ := json.Marshal(payload)
	return raw
}

func containsString(values []string, value string) bool {
	return slices.Contains(values, value)
}

func applyFailMessage(err error) string {
	var validationErr *ValidationError
	if errors.As(err, &validationErr) && validationErr.Error() != "" {
		// A typed validation failure names the fixable problem;
		// anything else stays generic so internal details never reach
		// the owner (the cause is logged instead).
		return truncateRunes(validationErr.Error(), errorMessageMaxChars)
	}
	return applyFailedMessage
}

// historyProposals picks, per assistant history message in this
// conversation, the earliest change proposal it owns. Follow-up and
// undo records share the original message but are not tool calls, so
// they never replay.
func historyProposals(proposals []*Proposal, conversationID int64, history []Message) []Proposal {
	byMessageID := map[int64]Proposal{}
	for _, proposal := range proposals {
		if proposal.ConversationID != conversationID {
			continue
		}
		if proposal.Kind == ProposalFollowup || proposal.Kind == ProposalUndo {
			continue
		}
		if current, ok := byMessageID[proposal.MessageID]; !ok || proposal.ID < current.ID {
			byMessageID[proposal.MessageID] = *proposal
		}
	}
	var out []Proposal
	for _, item := range history {
		if item.Role != RoleAssistant {
			continue
		}
		if proposal, ok := byMessageID[item.ID]; ok {
			out = append(out, proposal)
		}
	}
	return out
}

func userFailMessage(code string) string {
	if code == ErrorCodeModelUnavailable {
		return "The model is unavailable. Please try again."
	}
	return "The assistant could not finish that reply. Please try again."
}

type briefResult struct {
	Brief  SiteBrief
	Exists bool
}

func startOfDay(t time.Time) time.Time {
	t = t.UTC()
	return time.Date(t.Year(), t.Month(), t.Day(), 0, 0, 0, 0, time.UTC)
}

// Option configures a Service at construction time.
type Option func(*Service)

// WithTurnRunner attaches the agent loop that runs turns.
func WithTurnRunner(runner TurnRunner) Option {
	return func(s *Service) {
		s.runner = runner
	}
}

// WithCatalog attaches the tool catalog proposals are planned, applied,
// undone, and fingerprint-checked through.
func WithCatalog(catalog Catalog) Option {
	return func(s *Service) {
		s.catalog = catalog
	}
}

// WithPublisher attaches the live event publisher (the API hub).
func WithPublisher(publisher Publisher) Option {
	return func(s *Service) {
		s.publisher = publisher
	}
}

// WithConfig attaches the effective assistant configuration.
func WithConfig(cfg Config) Option {
	return func(s *Service) {
		s.config = cfg
	}
}

// WithClock attaches the time source. Tests pin it; production uses the
// wall clock.
func WithClock(now func() time.Time) Option {
	return func(s *Service) {
		s.now = now
	}
}

// WithLogger attaches the error logger failed applies are recorded
// through (error text only, never arguments).
func WithLogger(logger kernel.Logger) Option {
	return func(s *Service) {
		s.logger = logger
	}
}

// Service is the assistant application service: conversations, turns,
// proposals, follow-ups, and the site brief, over the repository, the turn
// runner, and the tool catalog ports.
type Service struct {
	repo      Repository
	runner    TurnRunner
	catalog   Catalog
	publisher Publisher
	config    Config
	now       func() time.Time
	logger    kernel.Logger

	mu      sync.Mutex
	cancels map[int64]context.CancelFunc

	turnLocksMu sync.Mutex
	turnLocks   map[int64]*sync.Mutex
}

var _ kernel.UserCleaner = (*Service)(nil)

func (s *Service) logError(format string, args ...any) {
	if s.logger != nil {
		s.logger.Error(format, args...)
		return
	}
	kernel.DefaultLogger().Error(format, args...)
}

func (s *Service) publish(ctx context.Context, conversationID int64, eventType string, payload any) {
	event := &Event{
		ConversationID: conversationID,
		Type:           eventType,
		Payload:        marshalPayload(payload),
		CreatedAt:      s.now(),
	}
	if err := s.repo.AppendEvent(ctx, event); err != nil {
		return
	}
	if s.publisher != nil {
		s.publisher.Publish(*event)
	}
}

func (s *Service) ownedConversation(
	ctx context.Context,
	actor Actor,
	conversationID int64,
) (*Conversation, error) {
	conv, err := s.repo.GetConversation(ctx, conversationID)
	if err != nil {
		return nil, fmt.Errorf("failed to get conversation: %w", err)
	}
	if conv == nil || conv.OwnerID != actor.UserID {
		return nil, ErrConversationNotFound
	}
	return conv, nil
}

func (s *Service) ownedProposal(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.repo.GetProposal(ctx, proposalID)
	if err != nil {
		return nil, fmt.Errorf("failed to get proposal: %w", err)
	}
	if proposal == nil {
		return nil, ErrProposalNotFound
	}
	if _, err := s.ownedConversation(ctx, actor, proposal.ConversationID); err != nil {
		if errors.Is(err, ErrConversationNotFound) {
			return nil, ErrProposalNotFound
		}
		return nil, err
	}
	return proposal, nil
}

func (s *Service) registerCancel(messageID int64, cancel context.CancelFunc) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cancels[messageID] = cancel
}

func (s *Service) unregisterCancel(messageID int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	delete(s.cancels, messageID)
}

// lockTurnStart serializes turn starts per conversation: the active-turn
// check and the pending-message insert must be atomic, or two sends racing
// in two tabs both pass the check and start two turns.
func (s *Service) lockTurnStart(conversationID int64) func() {
	s.turnLocksMu.Lock()
	lock, ok := s.turnLocks[conversationID]
	if !ok {
		lock = &sync.Mutex{}
		s.turnLocks[conversationID] = lock
	}
	s.turnLocksMu.Unlock()
	lock.Lock()
	return lock.Unlock
}

func (s *Service) cancelTurn(messageID int64) bool {
	s.mu.Lock()
	cancel, ok := s.cancels[messageID]
	s.mu.Unlock()
	if !ok {
		return false
	}
	cancel()
	return true
}

func (s *Service) failMessage(
	ctx context.Context,
	msg *Message,
	code string,
	message string,
) error {
	// Terminal saves run on a context that survives cancellation: a job
	// whose budget expired (or a turn the owner stopped) must still record
	// its outcome instead of leaving the message pending or running.
	saveCtx := context.WithoutCancel(ctx)
	msg.State = MessageStateFailed
	msg.ErrorCode = code
	msg.ErrorMessage = truncateRunes(message, errorMessageMaxChars)
	if err := s.repo.UpdateMessage(saveCtx, msg); err != nil {
		return fmt.Errorf("failed to save failed message: %w", err)
	}
	s.publish(saveCtx, msg.ConversationID, EventMessageUpdated, msg)
	s.publish(saveCtx, msg.ConversationID, EventError, map[string]any{
		"messageId": msg.ID,
		"code":      code,
		"message":   msg.ErrorMessage,
	})
	return nil
}

func (s *Service) runApply(
	ctx context.Context,
	actor Actor,
	proposal *Proposal,
) (result *Proposal, err error) {
	// A panicking tool must not strand the card in applying: fail it
	// conditionally (only if still applying) and report the stored row,
	// exactly like an apply error. The save runs without cancellation.
	defer func() {
		if recovered := recover(); recovered != nil {
			s.logError("assistant apply panicked for proposal %d: %v", proposal.ID, recovered)
			saveCtx := context.WithoutCancel(ctx)
			proposal.State = ProposalFailed
			proposal.Stage = ""
			proposal.ErrorCode = ErrorCodeApplyFailed
			proposal.ErrorMessage = applyFailedMessage
			updated, saveErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying)
			if saveErr != nil {
				result, err = nil, fmt.Errorf("failed to save failed proposal: %w", saveErr)
				return
			}
			if !updated {
				result, err = s.ownedProposal(saveCtx, actor, proposal.ID)
				return
			}
			s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
			result, err = proposal, nil
		}
	}()
	// Stage reports become proposal events, so the panel's progress
	// steps follow published stages instead of guessing. The reporter
	// wraps the caller's context, which replaces any job-stage reporter
	// the runner attached: the apply job itself is internal, and the
	// stages that matter to the owner ride the proposal stream.
	var stageMu sync.Mutex
	applyCtx := jobs.WithReporter(ctx, func(stage string, _ int) {
		stageMu.Lock()
		defer stageMu.Unlock()
		if stage == proposal.Stage {
			return
		}
		proposal.Stage = stage
		staged := *proposal
		s.publish(ctx, proposal.ConversationID, EventProposalUpserted, &staged)
	})
	jobs.Report(applyCtx, jobStageWorking, 0)
	outcome, err := s.catalog.ApplyChange(applyCtx, actor, *proposal)
	// The terminal write is conditional on the proposal still being
	// applying and runs without cancellation, so an expired job budget
	// cannot strand it there and a racing apply cannot overwrite the
	// outcome that landed first. A missed guard means another runner
	// already settled the proposal; report the stored row.
	saveCtx := context.WithoutCancel(ctx)
	if err != nil {
		s.logError("assistant apply failed for proposal %d: %v", proposal.ID, err)
		proposal.State = ProposalFailed
		proposal.Stage = ""
		proposal.ErrorCode = ErrorCodeApplyFailed
		proposal.ErrorMessage = applyFailMessage(err)
		updated, saveErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying)
		if saveErr != nil {
			return nil, fmt.Errorf("failed to save failed proposal: %w", saveErr)
		}
		if !updated {
			return s.ownedProposal(saveCtx, actor, proposal.ID)
		}
		s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
		return proposal, nil
	}
	proposal.State = ProposalApplied
	proposal.Stage = ""
	proposal.ErrorCode = ""
	proposal.ErrorMessage = ""
	proposal.Result = outcome.Result
	if len(outcome.Undo) > 0 {
		proposal.Undo = outcome.Undo
	}
	proposal.Followups = outcome.Followups
	proposal.AppliedAt = s.now()
	updated, saveErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying)
	if saveErr != nil {
		return nil, fmt.Errorf("failed to save applied proposal: %w", saveErr)
	}
	if !updated {
		return s.ownedProposal(saveCtx, actor, proposal.ID)
	}
	s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

// callFollowUp runs a follow-up tool call, turning a panic into an
// error so the caller's claim-release path runs instead of stranding
// the proposal in its claimed (applying/undone) state.
func (s *Service) callFollowUp(
	run func() (ApplyOutcome, error),
) (outcome ApplyOutcome, err error) {
	defer func() {
		if recovered := recover(); recovered != nil {
			outcome = ApplyOutcome{}
			err = fmt.Errorf("follow-up tool panicked: %v", recovered)
		}
	}()
	outcome, err = run()
	return outcome, err
}

// Status reports the assistant's enablement, limits, today's token use,
// pending proposals, and whether a site brief exists.
func (s *Service) Status(ctx context.Context, actor Actor) (Status, error) {
	today, err := s.repo.CountTodayTokens(ctx, startOfDay(s.now()))
	if err != nil {
		return Status{}, fmt.Errorf("failed to count today tokens: %w", err)
	}
	pending, err := s.repo.CountPendingProposals(ctx, actor.UserID)
	if err != nil {
		return Status{}, fmt.Errorf("failed to count pending proposals: %w", err)
	}
	brief, err := s.repo.GetSiteBrief(ctx)
	if err != nil {
		return Status{}, fmt.Errorf("failed to get site brief: %w", err)
	}
	return Status{
		Enabled:                 s.config.Enabled,
		MaxReadRounds:           s.config.MaxReadRounds,
		MaxContextMessages:      s.config.EffectiveMaxContextMessages(),
		DailyTokens:             s.config.DailyTokens,
		TodayTokens:             today,
		PendingProposals:        pending,
		HasSiteBrief:            brief != nil,
		MaxConversationsPerUser: s.config.EffectiveMaxConversationsPerUser(),
		SendsPerMinute:          s.config.SendsPerMinute,
	}, nil
}

// CreateConversation starts a thread for the actor, archiving the oldest
// active conversation when the per-user cap is exceeded.
func (s *Service) CreateConversation(
	ctx context.Context,
	actor Actor,
	title string,
) (*Conversation, error) {
	title = strings.TrimSpace(title)
	if runeLength(title) > MaxTitleChars {
		return nil, ErrInvalidRequest
	}
	if title == "" {
		title = DefaultConversationTitle
	}
	now := s.now()
	conv := &Conversation{
		OwnerID:       actor.UserID,
		Title:         title,
		Status:        ConversationActive,
		CreatedAt:     now,
		UpdatedAt:     now,
		LastMessageAt: now,
	}
	if err := s.repo.CreateConversation(ctx, conv); err != nil {
		return nil, fmt.Errorf("failed to create conversation: %w", err)
	}
	if err := s.archiveBeyondCap(ctx, actor); err != nil {
		return nil, err
	}
	s.publish(ctx, conv.ID, EventConversationUpdated, conv)
	return conv, nil
}

// conversationFlags loads one owner's running/pending flags keyed by
// conversation, for the history list and the archive cap.
func (s *Service) conversationFlags(
	ctx context.Context,
	ownerID int,
) (map[int64]*ConversationFlags, error) {
	flags, err := s.repo.ListConversationFlags(ctx, ownerID)
	if err != nil {
		return nil, fmt.Errorf("failed to list conversation flags: %w", err)
	}
	byConversation := make(map[int64]*ConversationFlags, len(flags))
	for _, flag := range flags {
		byConversation[flag.ConversationID] = flag
	}
	return byConversation, nil
}

func (s *Service) archiveBeyondCap(ctx context.Context, actor Actor) error {
	active, err := s.repo.ListConversations(ctx, actor.UserID)
	if err != nil {
		return fmt.Errorf("failed to list conversations: %w", err)
	}
	capCount := s.config.EffectiveMaxConversationsPerUser()
	kept := 0
	var flagByConversation map[int64]*ConversationFlags
	for _, conv := range active {
		if conv.Status != ConversationActive {
			continue
		}
		kept++
		if kept <= capCount {
			continue
		}
		// A thread with a waiting proposal or a running turn/apply
		// keeps its card reachable: the panel badge excludes
		// archived threads, so archiving it would strand the card
		// nowhere. It stays active past the cap until it settles.
		if flagByConversation == nil {
			flags, err := s.conversationFlags(ctx, actor.UserID)
			if err != nil {
				return err
			}
			flagByConversation = flags
		}
		if flag := flagByConversation[conv.ID]; flag != nil && (flag.Pending || flag.Running) {
			continue
		}
		conv.Status = ConversationArchived
		conv.UpdatedAt = s.now()
		if err := s.repo.UpdateConversation(ctx, conv); err != nil {
			return fmt.Errorf("failed to archive conversation: %w", err)
		}
	}
	return nil
}

// ListConversations returns the actor's conversations, newest first.
// Each row carries the history flags (Running, Pending) so the panel
// can show a spinner or waiting dot for threads never opened here:
// a stuck assistant message or an applying proposal means running,
// a proposed proposal means pending.
func (s *Service) ListConversations(
	ctx context.Context,
	actor Actor,
) ([]*Conversation, error) {
	convs, err := s.repo.ListConversations(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("failed to list conversations: %w", err)
	}
	if convs == nil {
		convs = []*Conversation{}
	}
	flagByConversation, err := s.conversationFlags(ctx, actor.UserID)
	if err != nil {
		return nil, err
	}
	for _, conv := range convs {
		if flag := flagByConversation[conv.ID]; flag != nil {
			conv.Running = flag.Running
			conv.Pending = flag.Pending
		}
	}
	return convs, nil
}

// GetConversation returns one owned conversation with one page of its
// messages (the newest DetailMessagePageSize, or the page ending before
// beforeID), its proposals, its last event seq, and whether an earlier
// page exists.
func (s *Service) GetConversation(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	beforeID int64,
) (*ConversationDetail, error) {
	conv, err := s.ownedConversation(ctx, actor, conversationID)
	if err != nil {
		return nil, err
	}
	if beforeID < 0 {
		return nil, ErrInvalidRequest
	}
	// One extra row past the page decides HasMore without a count query.
	messages, err := s.repo.ListMessagesBefore(ctx, conversationID, beforeID, DetailMessagePageSize+1)
	if err != nil {
		return nil, fmt.Errorf("failed to list messages: %w", err)
	}
	hasMore := len(messages) > DetailMessagePageSize
	if hasMore {
		messages = messages[len(messages)-DetailMessagePageSize:]
	}
	proposals, err := s.repo.ListProposalsByOwner(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("failed to list proposals: %w", err)
	}
	mine := make([]*Proposal, 0)
	for _, proposal := range proposals {
		if proposal.ConversationID == conversationID {
			mine = append(mine, proposal)
		}
	}
	if messages == nil {
		messages = []*Message{}
	}
	return &ConversationDetail{
		Conversation: conv,
		Messages:     messages,
		Proposals:    mine,
		LastSeq:      conv.LastSeq,
		HasMore:      hasMore,
	}, nil
}

// UpdateConversation renames and/or archives one owned conversation.
// Empty fields leave the current value unchanged.
func (s *Service) UpdateConversation(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	title string,
	status string,
) (*Conversation, error) {
	conv, err := s.ownedConversation(ctx, actor, conversationID)
	if err != nil {
		return nil, err
	}
	if status != "" && status != ConversationActive && status != ConversationArchived {
		return nil, ErrInvalidRequest
	}
	title = strings.TrimSpace(title)
	if runeLength(title) > MaxTitleChars {
		return nil, ErrInvalidRequest
	}
	if title != "" {
		conv.Title = title
	}
	if status != "" {
		conv.Status = status
	}
	conv.UpdatedAt = s.now()
	if err := s.repo.UpdateConversation(ctx, conv); err != nil {
		return nil, fmt.Errorf("failed to update conversation: %w", err)
	}
	s.publish(ctx, conv.ID, EventConversationUpdated, conv)
	return conv, nil
}

// DeleteConversation removes one owned conversation with its messages,
// proposals, and events.
func (s *Service) DeleteConversation(
	ctx context.Context,
	actor Actor,
	conversationID int64,
) error {
	if _, err := s.ownedConversation(ctx, actor, conversationID); err != nil {
		return err
	}
	if err := s.repo.DeleteConversation(ctx, conversationID); err != nil {
		return fmt.Errorf("failed to delete conversation: %w", err)
	}
	return nil
}

// StartTurn stores the owner message and a pending assistant message and
// returns both. The caller enqueues the background job that runs the turn.
// A repeated clientMessageID returns the earlier turn instead of starting
// one. Refusals: empty or too-long text, a second active turn, and a spent
// daily token cap.
func (s *Service) StartTurn(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	text string,
	pageContext string,
	clientMessageID string,
) (assistant *Message, owner *Message, isNew bool, err error) {
	conv, err := s.ownedConversation(ctx, actor, conversationID)
	if err != nil {
		return nil, nil, false, err
	}
	text = strings.TrimSpace(text)
	if text == "" {
		return nil, nil, false, ErrInvalidRequest
	}
	if runeLength(text) > MaxMessageChars {
		return nil, nil, false, ErrMessageTooLong
	}
	if runeLength(pageContext) > MaxPageContextChars || runeLength(clientMessageID) > MaxClientMessageIDChars {
		return nil, nil, false, ErrInvalidRequest
	}
	unlock := s.lockTurnStart(conversationID)
	defer unlock()
	existingOwner := false
	if clientMessageID != "" {
		owner, err = s.repo.FindMessageByClientID(ctx, conversationID, clientMessageID)
		if err != nil {
			return nil, nil, false, fmt.Errorf("failed to find message: %w", err)
		}
		if owner != nil {
			assistant, err = s.assistantAfter(ctx, conversationID, owner.ID)
			if err == nil {
				return assistant, owner, false, nil
			}
			if !errors.Is(err, ErrMessageNotFound) {
				return nil, nil, false, err
			}
			// The owner row landed but storing its assistant message
			// failed: fall through to create only the assistant
			// message below, so a retry with the same client id is not
			// deduped into a 404 forever.
			existingOwner = true
		}
	}
	if s.config.DailyTokens > 0 {
		used, err := s.repo.CountTodayTokens(ctx, startOfDay(s.now()))
		if err != nil {
			return nil, nil, false, fmt.Errorf("failed to count today tokens: %w", err)
		}
		if used >= s.config.DailyTokens {
			return nil, nil, false, ErrDailyTokenLimit
		}
	}
	active, err := s.repo.HasActiveTurn(ctx, conversationID)
	if err != nil {
		return nil, nil, false, fmt.Errorf("failed to check active turn: %w", err)
	}
	if active {
		return nil, nil, false, ErrTurnInProgress
	}
	// A conversation still carrying the default title takes its title
	// from its first owner message, so API-started threads are named
	// even when no panel PATCH ever lands.
	titleFromFirstMessage := false
	if !existingOwner && (conv.Title == "" || conv.Title == DefaultConversationTitle) {
		prior, err := s.repo.ListMessagesAfter(ctx, conversationID, 0)
		if err != nil {
			return nil, nil, false, fmt.Errorf("failed to list messages: %w", err)
		}
		titleFromFirstMessage = true
		for _, priorMsg := range prior {
			if priorMsg.Role == RoleOwner {
				titleFromFirstMessage = false
			}
		}
	}
	now := s.now()
	if !existingOwner {
		owner = &Message{
			ConversationID:  conversationID,
			Role:            RoleOwner,
			Text:            text,
			State:           MessageStateComplete,
			PageContext:     pageContext,
			ClientMessageID: clientMessageID,
			CreatedAt:       now,
		}
		if err := s.repo.CreateMessage(ctx, owner); err != nil {
			return nil, nil, false, fmt.Errorf("failed to store owner message: %w", err)
		}
	}
	assistant = &Message{
		ConversationID: conversationID,
		Role:           RoleAssistant,
		State:          MessageStatePending,
		CreatedAt:      now,
	}
	if err := s.repo.CreateMessage(ctx, assistant); err != nil {
		return nil, nil, false, fmt.Errorf("failed to store assistant message: %w", err)
	}
	if titleFromFirstMessage {
		conv.Title = truncateRunes(text, derivedTitleRunes)
	}
	conv.LastMessageAt = now
	conv.UpdatedAt = now
	if err := s.repo.UpdateConversation(ctx, conv); err != nil {
		// Both messages are already stored but no job will run this
		// turn (the caller gets the error and enqueues nothing), so
		// fail the pending assistant row best-effort — otherwise it
		// wedges the thread on "Thinking…" until Stop/restart and a
		// retry with the same client id returns it without starting
		// any work.
		_ = s.failMessage(ctx, assistant, ErrorCodeTurnFailed, userFailMessage(ErrorCodeTurnFailed))
		return nil, nil, false, fmt.Errorf("failed to touch conversation: %w", err)
	}
	s.publish(ctx, conversationID, EventMessageUpserted, owner)
	s.publish(ctx, conversationID, EventMessageUpserted, assistant)
	if titleFromFirstMessage {
		s.publish(ctx, conversationID, EventConversationUpdated, conv)
	}
	return assistant, owner, true, nil
}

func (s *Service) assistantAfter(
	ctx context.Context,
	conversationID int64,
	afterID int64,
) (*Message, error) {
	messages, err := s.repo.ListMessagesAfter(ctx, conversationID, afterID)
	if err != nil {
		return nil, fmt.Errorf("failed to list messages: %w", err)
	}
	for _, msg := range messages {
		if msg.Role == RoleAssistant {
			return msg, nil
		}
	}
	return nil, ErrMessageNotFound
}

// EventsAfter returns stored events past a seq, for stream replay and the
// polling fallback.
func (s *Service) EventsAfter(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	afterSeq int64,
) ([]*Event, error) {
	if _, err := s.ownedConversation(ctx, actor, conversationID); err != nil {
		return nil, err
	}
	events, err := s.repo.ListEvents(ctx, conversationID, afterSeq)
	if err != nil {
		return nil, fmt.Errorf("failed to list events: %w", err)
	}
	if events == nil {
		events = []*Event{}
	}
	return events, nil
}

// RunTurn executes one pending assistant message: mark it running, run the
// agent loop, then save text, trace, and usage. A change action becomes a
// proposal through the tool's Plan; a failed Plan keeps a note in the
// reply. The caller runs this inside the assistant_turn job.
func (s *Service) RunTurn(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	messageID int64,
) (err error) {
	msg, err := s.repo.GetMessage(ctx, messageID)
	if err != nil {
		return fmt.Errorf("failed to get message: %w", err)
	}
	if msg == nil || msg.ConversationID != conversationID {
		return ErrMessageNotFound
	}
	if _, err := s.ownedConversation(ctx, actor, conversationID); err != nil {
		// A transient lookup failure must not leave the pending
		// message stranded (it would refuse every later send); fail
		// it so the owner can retry. Another owner's message is
		// never touched.
		if !errors.Is(err, ErrConversationNotFound) && msg.State == MessageStatePending {
			_ = s.failMessage(ctx, msg, ErrorCodeTurnFailed, userFailMessage(ErrorCodeTurnFailed))
		}
		return err
	}
	// Only a pending message may start. Anything else (stopped by the
	// owner before the job ran, already settled by a duplicate job) is
	// left exactly as stored instead of being overwritten.
	if msg.State != MessageStatePending {
		return nil
	}
	if s.runner == nil {
		if err := s.failMessage(ctx, msg, ErrorCodeModelUnavailable, userFailMessage(ErrorCodeModelUnavailable)); err != nil {
			return err
		}
		return nil
	}
	runCtx, cancel := context.WithCancel(ctx)
	s.registerCancel(messageID, cancel)
	defer func() {
		s.unregisterCancel(messageID)
		cancel()
	}()
	msg.State = MessageStateRunning
	// Conditional on pending: a Stop that lands between the state
	// check above and this write must win, or the stopped message
	// would run anyway.
	updated, err := s.repo.UpdateMessageIfState(runCtx, msg, MessageStatePending)
	if err != nil {
		// Best effort: fail the message so it cannot sit pending (which
		// would refuse every later send) when even marking it running
		// failed. The original error is what the caller sees.
		_ = s.failMessage(ctx, msg, ErrorCodeTurnFailed, userFailMessage(ErrorCodeTurnFailed))
		return fmt.Errorf("failed to mark message running: %w", err)
	}
	if !updated {
		return nil
	}
	s.publish(runCtx, conversationID, EventMessageUpdated, msg)
	// A panicking read tool or model must not strand the message in
	// running: fail it like a turn error, exactly as runApply fails a
	// panicked apply. The save runs without cancellation (failMessage
	// drops it), and a failure to record the failure is the error the
	// caller sees.
	defer func() {
		if recovered := recover(); recovered != nil {
			err = s.failMessage(ctx, msg, ErrorCodeTurnFailed, userFailMessage(ErrorCodeTurnFailed))
		}
	}()

	history, err := s.repo.ListMessages(runCtx, conversationID, s.config.EffectiveMaxContextMessages())
	if err != nil {
		return s.failTurn(runCtx, msg, ErrorCodeTurnFailed, err)
	}
	before := make([]Message, 0, len(history))
	for _, item := range history {
		if item.ID == messageID {
			continue
		}
		before = append(before, *item)
	}
	// Best effort: a proposal-list failure replays history without
	// action lines instead of failing the whole turn.
	proposals, _ := s.repo.ListProposalsByOwner(runCtx, actor.UserID)
	brief, err := s.getBrief(runCtx)
	if err != nil {
		return s.failTurn(runCtx, msg, ErrorCodeTurnFailed, err)
	}
	ownerText := ""
	if len(before) > 0 {
		ownerText = before[len(before)-1].Text
	}
	input := TurnInput{
		Actor:              actor,
		ConversationID:     conversationID,
		AssistantMessageID: messageID,
		Text:               ownerText,
		Brief:              brief.Brief,
		BriefExists:        brief.Exists,
		History:            before,
		HistoryProposals:   historyProposals(proposals, conversationID, before),
	}
	if len(before) > 0 {
		input.PageContext = before[len(before)-1].PageContext
	}
	// Fresh site facts for the prompt; best-effort — the model can still
	// call site.summary itself.
	if s.catalog != nil {
		input.Summary, _ = s.catalog.RunRead(runCtx, actor, ToolSiteSummary, json.RawMessage(`{}`))
	}
	// Trace entries publish as the agent adds them, so the status line
	// can follow the work while the turn runs. Entries a runner returns
	// without the callback are published from the tail below instead.
	publishedTrace := 0
	var partial strings.Builder
	resetPartial := func() {
		wasPartial := partial.Len() > 0
		partial.Reset()
		msg.Text = ""
		if wasPartial {
			s.publish(runCtx, conversationID, EventMessageDelta, map[string]any{
				"messageId": messageID,
				"text":      "",
			})
		}
	}
	input.OnRoundReset = resetPartial
	input.OnTrace = func(entry TraceEntry) {
		publishedTrace++
		// Kept on the message as it goes, so the periodic partial save
		// persists the trace so far: a refresh mid-turn reopens with
		// the work already done visible, not an empty trace.
		msg.Trace = append(msg.Trace, entry)
		// A read round's lead-in text must not glue onto the next
		// round's reply (or linger in a stopped/failed bubble). The
		// agent traces it as a status entry before the read runs and
		// as a tool entry after, so both kinds clear the partial.
		if entry.Kind == TraceKindTool || entry.Kind == TraceKindStatus {
			resetPartial()
		}
		s.publish(runCtx, conversationID, EventTraceAdded, map[string]any{
			"messageId": messageID,
			"trace":     entry,
		})
	}
	lastSave := s.now()
	onDelta := func(delta string) {
		partial.WriteString(delta)
		msg.Text = partial.String()
		// One stored event per save cadence, not per token: the payload
		// carries the full partial text, so coalescing loses nothing.
		if s.now().Sub(lastSave) >= partialSaveInterval {
			lastSave = s.now()
			_ = s.repo.UpdateMessage(runCtx, msg)
			s.publish(runCtx, conversationID, EventMessageDelta, map[string]any{
				"messageId": messageID,
				"text":      msg.Text,
			})
		}
	}
	outcome, runErr := s.runner.RunTurn(runCtx, input, onDelta)
	if runErr != nil {
		if errors.Is(runCtx.Err(), context.Canceled) {
			msg.State = MessageStateStopped
			msg.Text = partial.String()
			msg.Trace = outcome.Trace
			msg.PromptTokens = outcome.PromptTokens
			msg.CompletionTokens = outcome.CompletionTokens
			// The cancellation may be the caller's own disconnect
			// (Prefer: wait), so the stopped save must not ride ctx.
			saveCtx := context.WithoutCancel(ctx)
			if err := s.repo.UpdateMessage(saveCtx, msg); err != nil {
				return fmt.Errorf("failed to save stopped message: %w", err)
			}
			s.publish(saveCtx, conversationID, EventMessageUpdated, msg)
			return nil
		}
		code := ErrorCodeTurnFailed
		if errors.Is(runErr, ErrModelUnavailable) {
			code = ErrorCodeModelUnavailable
		}
		msg.Text = partial.String()
		msg.Trace = outcome.Trace
		msg.PromptTokens = outcome.PromptTokens
		msg.CompletionTokens = outcome.CompletionTokens
		return s.failMessage(ctx, msg, code, userFailMessage(code))
	}
	msg.Text = outcome.Text
	msg.Trace = outcome.Trace
	msg.PromptTokens = outcome.PromptTokens
	msg.CompletionTokens = outcome.CompletionTokens
	if outcome.Action != nil {
		if proposal, planErr := s.planProposal(runCtx, actor, msg, outcome.Action); planErr != nil {
			var validationErr *ValidationError
			if errors.As(planErr, &validationErr) && validationErr.Error() != "" {
				// A typed validation failure names the fixable
				// problem; anything else stays generic so internal
				// details never reach the owner.
				msg.Text = strings.TrimSpace(msg.Text) + "\n\nI could not prepare that change: " + validationErr.Error()
			} else {
				msg.Text = strings.TrimSpace(msg.Text) + "\n\nI could not prepare that change. Please try again."
			}
		} else {
			proposal.MessageID = msg.ID
			if err := s.repo.CreateProposal(runCtx, proposal); err != nil {
				return s.failTurn(runCtx, msg, ErrorCodeTurnFailed, err)
			}
			s.publish(runCtx, conversationID, EventProposalUpserted, proposal)
		}
	}
	msg.State = MessageStateComplete
	// Terminal save on a cancellation-surviving context: the job budget
	// may have expired while the reply was being produced.
	saveCtx := context.WithoutCancel(ctx)
	if err := s.repo.UpdateMessage(saveCtx, msg); err != nil {
		return fmt.Errorf("failed to save completed message: %w", err)
	}
	// Entries already published live via OnTrace are not repeated; only
	// a runner that returned its trace without the callback lands here.
	for _, entry := range outcome.Trace[min(publishedTrace, len(outcome.Trace)):] {
		s.publish(saveCtx, conversationID, EventTraceAdded, map[string]any{
			"messageId": msg.ID,
			"trace":     entry,
		})
	}
	s.publish(saveCtx, conversationID, EventMessageUpdated, msg)
	return nil
}

func (s *Service) planProposal(
	ctx context.Context,
	actor Actor,
	msg *Message,
	action *Action,
) (*Proposal, error) {
	if s.catalog == nil {
		return nil, ErrToolNotFound
	}
	descriptor, ok := s.catalog.Descriptor(action.Tool)
	if !ok || descriptor.Kind != ToolKindChange {
		return nil, ErrToolNotFound
	}
	plan, err := s.catalog.PlanChange(ctx, actor, action.Tool, action.Arguments)
	if err != nil {
		return nil, err
	}
	return &Proposal{
		ConversationID: msg.ConversationID,
		Kind:           plan.Kind,
		Title:          plan.Title,
		Summary:        plan.Summary,
		Changes:        plan.Changes,
		Preview:        plan.Preview,
		Risk:           plan.Risk,
		State:          ProposalProposed,
		Arguments:      action.Arguments,
		Fingerprint:    plan.Fingerprint,
		Undo:           plan.Undo,
		CreatedAt:      s.now(),
	}, nil
}

func (s *Service) failTurn(ctx context.Context, msg *Message, code string, err error) error {
	if failErr := s.failMessage(ctx, msg, code, userFailMessage(code)); failErr != nil {
		return failErr
	}
	return err
}

func (s *Service) getBrief(ctx context.Context) (briefResult, error) {
	brief, err := s.repo.GetSiteBrief(ctx)
	if err != nil {
		return briefResult{}, fmt.Errorf("failed to get site brief: %w", err)
	}
	result := briefResult{}
	if brief != nil {
		result.Brief = *brief
	}
	// An all-empty stored row (what an undo of the first brief
	// restores) reads as no brief, matching the PUT handler.
	result.Exists = brief != nil && !brief.IsZero()
	return result, nil
}

// StopTurn cancels a running turn and marks its message stopped, keeping
// the partial text.
func (s *Service) StopTurn(ctx context.Context, actor Actor, messageID int64) error {
	msg, err := s.repo.GetMessage(ctx, messageID)
	if err != nil {
		return fmt.Errorf("failed to get message: %w", err)
	}
	if msg == nil {
		return ErrMessageNotFound
	}
	if _, err := s.ownedConversation(ctx, actor, msg.ConversationID); err != nil {
		return err
	}
	if msg.State != MessageStatePending && msg.State != MessageStateRunning {
		return ErrInvalidRequest
	}
	s.cancelTurn(messageID)
	// Conditional on the state read above: a reply that completed in
	// the meantime must not be overwritten with stopped.
	expectedState := msg.State
	msg.State = MessageStateStopped
	updated, err := s.repo.UpdateMessageIfState(ctx, msg, expectedState)
	if err != nil {
		return fmt.Errorf("failed to mark message stopped: %w", err)
	}
	if !updated {
		// The turn may have settled between the read above and this
		// write; the stop still took effect (the turn was cancelled),
		// so a row that is already terminal is a success, not a 400.
		current, err := s.repo.GetMessage(ctx, messageID)
		if err != nil {
			return fmt.Errorf("failed to reload message after stop: %w", err)
		}
		if current != nil && (current.State == MessageStateComplete || current.State == MessageStateFailed || current.State == MessageStateStopped) {
			return nil
		}
		return ErrInvalidRequest
	}
	s.publish(ctx, msg.ConversationID, EventMessageUpdated, msg)
	return nil
}

// FailAssistantMessage marks a pending assistant message failed. The
// handler calls it when enqueueing the turn job failed, so the owner can
// retry instead of the conversation refusing every later send with
// turn_in_progress. A message that already left pending (the owner
// stopped it meanwhile) is left untouched.
func (s *Service) FailAssistantMessage(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	messageID int64,
	code string,
	message string,
) error {
	if _, err := s.ownedConversation(ctx, actor, conversationID); err != nil {
		return err
	}
	msg, err := s.repo.GetMessage(ctx, messageID)
	if err != nil {
		return fmt.Errorf("failed to get message: %w", err)
	}
	if msg == nil || msg.ConversationID != conversationID {
		return ErrMessageNotFound
	}
	if msg.State != MessageStatePending {
		return nil
	}
	return s.failMessage(ctx, msg, code, message)
}

// GetProposal returns one owned proposal.
func (s *Service) GetProposal(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	return s.ownedProposal(ctx, actor, proposalID)
}

// ListProposals returns the actor's proposals, optionally limited to one
// conversation and a set of states.
func (s *Service) ListProposals(
	ctx context.Context,
	actor Actor,
	conversationID int64,
	states []string,
) ([]*Proposal, error) {
	if conversationID > 0 {
		if _, err := s.ownedConversation(ctx, actor, conversationID); err != nil {
			return nil, err
		}
	}
	all, err := s.repo.ListProposalsByOwner(ctx, actor.UserID)
	if err != nil {
		return nil, fmt.Errorf("failed to list proposals: %w", err)
	}
	out := make([]*Proposal, 0)
	for _, proposal := range all {
		if conversationID > 0 && proposal.ConversationID != conversationID {
			continue
		}
		if len(states) > 0 && !containsString(states, proposal.State) {
			continue
		}
		out = append(out, proposal)
	}
	return out, nil
}

// ConfirmProposal moves a proposed proposal to applying after re-checking
// its fingerprint against the present site state. The caller enqueues the
// apply job (or runs RunProposal inline for Prefer: wait).
func (s *Service) ConfirmProposal(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalProposed {
		return nil, ErrProposalNotPending
	}
	if s.catalog == nil {
		return nil, ErrToolNotFound
	}
	current, err := s.catalog.CurrentFingerprint(ctx, actor, *proposal)
	if err != nil {
		return nil, fmt.Errorf("failed to check proposal fingerprint: %w", err)
	}
	if current != proposal.Fingerprint {
		return nil, ErrStaleProposal
	}
	proposal.State = ProposalApplying
	proposal.ConfirmedBy = actor.UserID
	proposal.DecidedAt = s.now()
	updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalProposed)
	if err != nil {
		return nil, fmt.Errorf("failed to confirm proposal: %w", err)
	}
	if !updated {
		return nil, ErrProposalNotPending
	}
	s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

// RunProposal applies a confirmed proposal. It is the assistant_apply job
// body (and the inline body for Prefer: wait and follow-up retries). An
// apply failure is recorded on the proposal and returned as the proposal,
// not as an error, so callers can show the failed card.
func (s *Service) RunProposal(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalApplying {
		return nil, ErrProposalNotPending
	}
	if s.catalog == nil {
		return nil, ErrToolNotFound
	}
	return s.runApply(ctx, actor, proposal)
}

// RevertProposalToProposed moves an applying proposal back to proposed.
// The handler calls it when enqueueing the apply job failed, so the owner
// can confirm again instead of facing a proposal stuck in applying.
func (s *Service) RevertProposalToProposed(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalApplying {
		return proposal, nil
	}
	proposal.State = ProposalProposed
	proposal.ConfirmedBy = 0
	proposal.DecidedAt = time.Time{}
	proposal.JobID = ""
	updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalApplying)
	if err != nil {
		return nil, fmt.Errorf("failed to revert proposal: %w", err)
	}
	if !updated {
		return s.ownedProposal(ctx, actor, proposalID)
	}
	s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

// RejectProposal dismisses a proposed or failed proposal. A failed card
// must be dismissible for good, not only hidden in the panel.
func (s *Service) RejectProposal(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalProposed && proposal.State != ProposalFailed {
		return nil, ErrProposalNotPending
	}
	fromState := proposal.State
	proposal.State = ProposalRejected
	proposal.DecidedAt = s.now()
	updated, err := s.repo.UpdateProposalIfState(ctx, proposal, fromState)
	if err != nil {
		return nil, fmt.Errorf("failed to reject proposal: %w", err)
	}
	if !updated {
		return nil, ErrProposalNotPending
	}
	s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

// FollowUp runs a one-click follow-up on an applied (or failed, for retry)
// proposal. The click is the confirmation. activate and undo record a new
// applied proposal of kind followup/undo so the audit stays complete;
// retry re-runs the same proposal.
func (s *Service) FollowUp(
	ctx context.Context,
	actor Actor,
	proposalID int64,
	action string,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	switch action {
	case FollowUpRetry:
		prepared, err := s.PrepareRetry(ctx, actor, proposalID)
		if err != nil {
			return nil, err
		}
		return s.runApply(ctx, actor, prepared)
	case FollowUpActivate:
		if proposal.State != ProposalApplied {
			return nil, ErrInvalidRequest
		}
		if s.catalog == nil {
			return nil, ErrToolNotFound
		}
		// Claim the proposal before running the tool so a double-click
		// cannot run it twice; the claim is released on failure.
		proposal.State = ProposalApplying
		updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalApplied)
		if err != nil {
			return nil, fmt.Errorf("failed to claim proposal for follow-up: %w", err)
		}
		if !updated {
			return nil, ErrProposalNotPending
		}
		// The claim release, the follow-up record, and the final write
		// run without cancellation: the panel aborts this request
		// after ten seconds, and a lost write here would strand the
		// card in applying forever.
		saveCtx := context.WithoutCancel(ctx)
		outcome, err := s.callFollowUp(
			func() (ApplyOutcome, error) {
				return s.catalog.ApplyFollowUp(saveCtx, actor, *proposal, action)
			},
		)
		if err != nil {
			proposal.State = ProposalApplied
			if _, revertErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying); revertErr != nil {
				return nil, errors.Join(err, fmt.Errorf("failed to release proposal after follow-up failure: %w", revertErr))
			}
			s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
			return nil, err
		}
		// The audit record keeps the arguments that actually ran
		// (design §12.7): the activation the catalog applied, not
		// the source theme.generate brief.
		var activated struct {
			Theme string `json:"theme"`
		}
		_ = json.Unmarshal(proposal.Result, &activated)
		if activated.Theme == "" {
			var source struct {
				Name string `json:"name"`
			}
			_ = json.Unmarshal(proposal.Arguments, &source)
			activated.Theme = source.Name
		}
		record, err := s.recordFollowUp(
			saveCtx,
			actor,
			proposal,
			ProposalFollowup,
			marshalPayload(map[string]any{"name": activated.Theme}),
			outcome,
		)
		if err != nil {
			proposal.State = ProposalApplied
			if _, revertErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying); revertErr != nil {
				return nil, errors.Join(err, fmt.Errorf("failed to release proposal after follow-up failure: %w", revertErr))
			}
			s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
			return nil, err
		}
		proposal.State = ProposalApplied
		// The follow-up ran off this card; clear it before the final
		// publish so the applied card cannot offer it (and record it)
		// again on every reopen. Clear the undo too: it would delete
		// the now-live theme, which the store refuses. The follow-up
		// record carries its own undo back to the previous theme.
		proposal.Followups = nil
		proposal.Undo = nil
		if _, err := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalApplying); err != nil {
			// The follow-up already ran and was recorded, so this
			// write must land: fall back to an unconditional save
			// rather than leaving the card applying until a restart
			// sweep (which would also offer the follow-up again).
			if fallbackErr := s.repo.UpdateProposal(saveCtx, proposal); fallbackErr != nil {
				return nil, errors.Join(
					fmt.Errorf("failed to save applied proposal after follow-up: %w", err),
					fmt.Errorf("failed to save applied proposal unconditionally after follow-up: %w", fallbackErr),
				)
			}
		}
		s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
		return record, nil
	case FollowUpUndo:
		if proposal.State != ProposalApplied {
			return nil, ErrInvalidRequest
		}
		if s.catalog == nil {
			return nil, ErrToolNotFound
		}
		// Claim by marking undone before running the tool so a
		// double-click cannot undo twice; reversed on failure.
		proposal.State = ProposalUndone
		updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalApplied)
		if err != nil {
			return nil, fmt.Errorf("failed to mark proposal undone: %w", err)
		}
		if !updated {
			return nil, ErrProposalNotPending
		}
		// As with activate, the claim release and the record run
		// without cancellation so a timed-out request cannot strand
		// the card falsely undone (which undo cannot retry from).
		saveCtx := context.WithoutCancel(ctx)
		outcome, err := s.callFollowUp(
			func() (ApplyOutcome, error) {
				return s.catalog.UndoChange(saveCtx, actor, *proposal)
			},
		)
		if err != nil {
			proposal.State = ProposalApplied
			if _, revertErr := s.repo.UpdateProposalIfState(saveCtx, proposal, ProposalUndone); revertErr != nil {
				return nil, errors.Join(err, fmt.Errorf("failed to release proposal after undo failure: %w", revertErr))
			}
			s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
			return nil, err
		}
		s.publish(saveCtx, proposal.ConversationID, EventProposalUpserted, proposal)
		record, err := s.recordFollowUp(
			saveCtx,
			actor,
			proposal,
			ProposalUndo,
			proposal.Undo,
			outcome,
		)
		if err != nil {
			// The undo tool already ran, so the site matches the
			// claim: leave the source undone instead of reverting
			// it to applied with a live Undo that would undo an
			// already-reverted site a second time. Only the audit
			// record is missing.
			return nil, err
		}
		return record, nil
	default:
		return nil, ErrInvalidRequest
	}
}

// PrepareRetry moves a failed proposal back to applying after re-checking
// its fingerprint, exactly like ConfirmProposal checks a proposed one, so
// a stale retry cannot run against changed site state with a stale undo
// payload. The caller enqueues the apply job (or runs RunProposal inline
// for Prefer: wait).
func (s *Service) PrepareRetry(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalFailed {
		return nil, ErrInvalidRequest
	}
	if s.catalog == nil {
		return nil, ErrToolNotFound
	}
	current, err := s.catalog.CurrentFingerprint(ctx, actor, *proposal)
	if err != nil {
		return nil, fmt.Errorf("failed to check proposal fingerprint: %w", err)
	}
	if current != proposal.Fingerprint {
		return nil, ErrStaleProposal
	}
	proposal.State = ProposalApplying
	proposal.ErrorCode = ""
	proposal.ErrorMessage = ""
	proposal.ConfirmedBy = actor.UserID
	proposal.DecidedAt = s.now()
	updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalFailed)
	if err != nil {
		return nil, fmt.Errorf("failed to retry proposal: %w", err)
	}
	if !updated {
		return nil, ErrProposalNotPending
	}
	s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

// RevertRetryToFailed moves a retrying (applying) proposal back to failed.
// The handler calls it when enqueueing the retry's apply job failed, so
// the owner can retry again instead of facing a stuck applying card.
func (s *Service) RevertRetryToFailed(
	ctx context.Context,
	actor Actor,
	proposalID int64,
) (*Proposal, error) {
	proposal, err := s.ownedProposal(ctx, actor, proposalID)
	if err != nil {
		return nil, err
	}
	if proposal.State != ProposalApplying {
		return proposal, nil
	}
	proposal.State = ProposalFailed
	proposal.ErrorCode = ErrorCodeApplyFailed
	proposal.ErrorMessage = "The apply could not be queued. Please retry."
	updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalApplying)
	if err != nil {
		return nil, fmt.Errorf("failed to revert retry: %w", err)
	}
	if !updated {
		return s.ownedProposal(ctx, actor, proposalID)
	}
	s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
	return proposal, nil
}

func (s *Service) recordFollowUp(
	ctx context.Context,
	actor Actor,
	original *Proposal,
	kind string,
	arguments json.RawMessage,
	outcome ApplyOutcome,
) (*Proposal, error) {
	now := s.now()
	record := &Proposal{
		ConversationID: original.ConversationID,
		MessageID:      original.MessageID,
		Kind:           kind,
		Title:          outcome.Label,
		State:          ProposalApplied,
		Arguments:      arguments,
		Result:         outcome.Result,
		Undo:           outcome.Undo,
		Followups:      outcome.Followups,
		ConfirmedBy:    actor.UserID,
		CreatedAt:      now,
		DecidedAt:      now,
		AppliedAt:      now,
	}
	if err := s.repo.CreateProposal(ctx, record); err != nil {
		return nil, fmt.Errorf("failed to record follow-up: %w", err)
	}
	s.publish(ctx, record.ConversationID, EventProposalUpserted, record)
	return record, nil
}

// GetSiteBrief returns the stored site brief and whether one exists.
func (s *Service) GetSiteBrief(ctx context.Context) (SiteBrief, bool, error) {
	result, err := s.getBrief(ctx)
	if err != nil {
		return SiteBrief{}, false, err
	}
	return result.Brief, result.Exists, nil
}

// UpdateSiteBrief replaces the stored site brief. An empty brief clears
// the stored one: the panel's Clear sends {}, and the new-site greeting
// must come back.
func (s *Service) UpdateSiteBrief(
	ctx context.Context,
	actor Actor,
	brief SiteBrief,
) (SiteBrief, error) {
	for _, field := range []string{brief.Business, brief.Audience, brief.Tone, brief.Look, brief.MustHave, brief.Avoid} {
		if runeLength(field) > MaxBriefFieldChars {
			return SiteBrief{}, ErrInvalidRequest
		}
	}
	if brief.IsZero() {
		if err := s.repo.DeleteSiteBrief(ctx); err != nil {
			return SiteBrief{}, fmt.Errorf("failed to clear site brief: %w", err)
		}
		return brief, nil
	}
	if err := s.repo.PutSiteBrief(ctx, brief, actor.UserID); err != nil {
		return SiteBrief{}, fmt.Errorf("failed to save site brief: %w", err)
	}
	return brief, nil
}

// SweepStuck fails work a restart stranded: assistant messages still
// pending or running and proposals still applying. The job store is
// in-memory, so a restart loses those jobs; without the sweep the
// conversation would refuse new turns and the proposal could never move.
// The composition root calls it once at startup, after migrations.
func (s *Service) SweepStuck(ctx context.Context) error {
	messages, err := s.repo.ListStuckMessages(ctx)
	if err != nil {
		return fmt.Errorf("failed to list stuck messages: %w", err)
	}
	for _, msg := range messages {
		if err := s.failMessage(ctx, msg, ErrorCodeInterrupted, "The assistant was interrupted before this finished. Please retry."); err != nil {
			return err
		}
	}
	proposals, err := s.repo.ListApplyingProposals(ctx)
	if err != nil {
		return fmt.Errorf("failed to list applying proposals: %w", err)
	}
	for _, proposal := range proposals {
		proposal.State = ProposalFailed
		proposal.ErrorCode = ErrorCodeInterrupted
		proposal.ErrorMessage = "The assistant was interrupted before this finished. Please retry."
		updated, err := s.repo.UpdateProposalIfState(ctx, proposal, ProposalApplying)
		if err != nil {
			return fmt.Errorf("failed to sweep proposal: %w", err)
		}
		if updated {
			s.publish(ctx, proposal.ConversationID, EventProposalUpserted, proposal)
		}
	}
	return nil
}

// DeleteByUserID removes a user's conversations with everything in them.
// It is the kernel.UserCleaner the account-deletion hook calls when an
// account is erased.
func (s *Service) DeleteByUserID(ctx context.Context, userID int) error {
	if err := s.repo.DeleteByUserID(ctx, userID); err != nil {
		return fmt.Errorf("failed to delete assistant data by user: %w", err)
	}
	return nil
}

// NewService creates an assistant Service on the given repository. The
// composition root attaches the runner, catalog, publisher, and config via
// options.
func NewService(
	repo Repository,
	opts ...Option,
) *Service {
	s := &Service{
		repo: repo,
		config: Config{
			Enabled:        true,
			MaxReadRounds:  3,
			SendsPerMinute: 10,
		},
		now:       time.Now,
		cancels:   map[int64]context.CancelFunc{},
		turnLocks: map[int64]*sync.Mutex{},
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
