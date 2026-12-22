// Package assistant is the Lesstruct Assistant module's domain layer: the
// conversation model, the turn/proposal lifecycle, the site brief, and the
// ports the service orchestrates (repository, turn runner, tool catalog,
// publisher). It imports only the standard library and published kernel
// language; the agent loop, the tool catalog, HTTP and SQL adapters live in
// sibling packages that implement these ports.
package assistant

import (
	"encoding/json"
	"errors"
	"time"
)

const (
	// DefaultMaxContextMessages is the default number of history messages a
	// turn sends to the model.
	DefaultMaxContextMessages = 30
	// DefaultMaxConversationsPerUser caps a user's active conversations;
	// creating past the cap archives the oldest.
	DefaultMaxConversationsPerUser = 20
	// MaxMessageChars caps one owner message at 8,000 characters.
	MaxMessageChars = 8000
	// MaxTitleChars caps a conversation title.
	MaxTitleChars = 255
	// MaxBriefFieldChars caps each site-brief field, so one brief cannot
	// flood every model call's prompt.
	MaxBriefFieldChars = 2000
	// MaxPageContextChars caps the page context stored with an owner
	// message; the prompt truncates it further.
	MaxPageContextChars = 4000
	// MaxClientMessageIDChars caps the dedupe key; the MySQL column is
	// VARCHAR(128).
	MaxClientMessageIDChars = 128
	// DefaultConversationTitle is used when a conversation is created
	// without a title.
	DefaultConversationTitle = "New conversation"
	// DetailMessagePageSize caps the messages one conversation detail
	// returns; earlier pages load through the before cursor.
	DetailMessagePageSize = 200

	// TraceKindTool marks a trace entry for a tool call.
	TraceKindTool = "tool"
	// TraceKindStatus marks a trace entry carrying model status text.
	TraceKindStatus = "status"
	// TraceStatusOK marks a tool trace entry that succeeded.
	TraceStatusOK = "ok"
	// TraceStatusFailed marks a tool trace entry that failed.
	TraceStatusFailed = "failed"

	// RoleOwner marks a message written by the site owner.
	RoleOwner = "owner"
	// RoleAssistant marks a message written by the assistant.
	RoleAssistant = "assistant"

	// MessageStatePending means the assistant turn has not started yet.
	MessageStatePending = "pending"
	// MessageStateRunning means the turn is executing.
	MessageStateRunning = "running"
	// MessageStateComplete means the turn finished.
	MessageStateComplete = "complete"
	// MessageStateFailed means the turn errored.
	MessageStateFailed = "failed"
	// MessageStateStopped means the owner stopped the turn.
	MessageStateStopped = "stopped"

	// ConversationActive is the live conversation state.
	ConversationActive = "active"
	// ConversationArchived hides the conversation from the active list.
	ConversationArchived = "archived"

	// ProposalProposed waits for the owner to confirm or reject it.
	ProposalProposed = "proposed"
	// ProposalApplying means the owner confirmed and the work is running.
	ProposalApplying = "applying"
	// ProposalApplied means the work finished. It may carry follow-ups.
	ProposalApplied = "applied"
	// ProposalFailed means the work errored and can be retried.
	ProposalFailed = "failed"
	// ProposalRejected means the owner dismissed it.
	ProposalRejected = "rejected"
	// ProposalUndone means an undo ran after it was applied.
	ProposalUndone = "undone"

	// RiskLow marks a reversible, owner-scoped change.
	RiskLow = "low"
	// RiskMedium marks a change with wider effect (a new theme, a
	// moderation decision).
	RiskMedium = "medium"
	// RiskHigh marks a public-facing change (a posted reply).
	RiskHigh = "high"

	// ProposalFollowup is the kind of the record an activate follow-up
	// writes.
	ProposalFollowup = "followup"
	// ProposalUndo is the kind of the record an undo follow-up writes.
	ProposalUndo = "undo"
	// ErrorCodeTurnFailed is the message error code for a turn that did
	// not finish.
	ErrorCodeTurnFailed = "turn_failed"
	// ErrorCodeModelUnavailable is the message error code for a model
	// failure.
	ErrorCodeModelUnavailable = "model_unavailable"
	// ErrorCodeApplyFailed is the proposal error code for a change that
	// did not apply.
	ErrorCodeApplyFailed = "apply_failed"
	// ErrorCodeInterrupted is the error code for work a restart stranded.
	ErrorCodeInterrupted = "interrupted"
	// ToolKindRead marks a catalog tool that only looks things up.
	ToolKindRead = "read"
	// ToolKindChange marks a catalog tool that changes the site after a
	// confirm, follow-up click, or undo click.
	ToolKindChange = "change"
	// ToolSiteSummary is the read tool returning the fresh site summary.
	ToolSiteSummary = "site.summary"
	// ToolThemeActivate is the theme activation change tool.
	ToolThemeActivate = "theme.activate"
	// ToolThemeGenerate is the theme generation change tool.
	ToolThemeGenerate = "theme.generate"
	// ToolThemeRevise is the theme revision change tool.
	ToolThemeRevise = "theme.revise"
	// ToolPluginList is the plugin list read tool.
	ToolPluginList = "plugin.list"
	// ToolPluginGet is the plugin inspect read tool.
	ToolPluginGet = "plugin.get"
	// ToolPluginGenerate is the plugin generation change tool.
	ToolPluginGenerate = "plugin.generate"
	// ToolPluginRevise is the plugin revision change tool.
	ToolPluginRevise = "plugin.revise"
	// ToolModuleList is the module list read tool.
	ToolModuleList = "module.list"
	// ToolModuleGet is the module inspect read tool.
	ToolModuleGet = "module.get"
	// ToolModuleGenerate is the module generation change tool.
	ToolModuleGenerate = "module.generate"
	// ToolModuleRevise is the module revision change tool.
	ToolModuleRevise = "module.revise"
	// ToolPostTypeList is the post type list read tool.
	ToolPostTypeList = "posttype.list"
	// ToolPostTypeGet is the post type inspect read tool.
	ToolPostTypeGet = "posttype.get"
	// ToolPostTypeCreate is the post type creation change tool.
	ToolPostTypeCreate = "posttype.create"
	// ToolPostTypeUpdate is the post type update change tool.
	ToolPostTypeUpdate = "posttype.update"
	// ToolPostTypeDelete is the post type deletion change tool.
	ToolPostTypeDelete = "posttype.delete"

	// FollowUpActivate is the one-click activation follow-up.
	FollowUpActivate = "activate"
	// FollowUpUndo is the one-click undo follow-up.
	FollowUpUndo = "undo"
	// FollowUpRetry is the one-click retry of a failed proposal.
	FollowUpRetry = "retry"

	// EventHello announces the last stored seq when a stream opens.
	EventHello = "hello"
	// EventMessageUpserted announces a created or replaced message.
	EventMessageUpserted = "message.upserted"
	// EventMessageDelta carries streamed reply text.
	EventMessageDelta = "message.delta"
	// EventMessageUpdated announces a message state change.
	EventMessageUpdated = "message.updated"
	// EventTraceAdded announces a tool trace entry.
	EventTraceAdded = "trace.added"
	// EventProposalUpserted announces a created or changed proposal.
	EventProposalUpserted = "proposal.upserted"
	// EventConversationUpdated announces a conversation change.
	EventConversationUpdated = "conversation.updated"
	// EventError announces a turn failure.
	EventError = "error"
)

var (
	// ErrConversationNotFound is returned for a missing conversation or one
	// owned by another user (ownership is never disclosed).
	ErrConversationNotFound = errors.New("conversation not found")
	// ErrMessageNotFound is returned for a missing message.
	ErrMessageNotFound = errors.New("message not found")
	// ErrMessageTooLong is returned when owner text exceeds the cap.
	ErrMessageTooLong = errors.New("message is too long")
	// ErrTurnInProgress is returned when a conversation already has an
	// active turn.
	ErrTurnInProgress = errors.New("a turn is already in progress")
	// ErrProposalNotFound is returned for a missing proposal or one owned
	// by another user.
	ErrProposalNotFound = errors.New("proposal not found")
	// ErrProposalNotPending is returned when confirming or rejecting a
	// proposal that is not waiting for the owner.
	ErrProposalNotPending = errors.New("proposal is not pending")
	// ErrStaleProposal is returned when a proposal's fingerprint no longer
	// matches the site state it was planned against.
	ErrStaleProposal = errors.New("proposal is stale")
	// ErrInvalidRequest is returned for malformed or out-of-range input.
	ErrInvalidRequest = errors.New("invalid request")
	// ErrModelUnavailable is returned when the model call fails.
	ErrModelUnavailable = errors.New("model unavailable")
	// ErrDailyTokenLimit is returned when today's token cap is spent.
	ErrDailyTokenLimit = errors.New("daily token limit reached")
	// ErrToolNotFound is returned when a tool name is not in the catalog.
	ErrToolNotFound = errors.New("tool not found")
	// ErrThemeActive is returned when undoing a generated theme that
	// is currently live: another theme must be activated first.
	ErrThemeActive = errors.New("theme active")
)

// ValidationError is a tool validation failure whose message is safe to
// show the owner verbatim: it names the fixable problem (for example a
// theme that already exists), never an internal detail. It counts as
// ErrInvalidRequest for callers that map errors to responses.
type ValidationError struct {
	Message string
}

// Error returns the safe-to-show validation message.
func (e *ValidationError) Error() string {
	return e.Message
}

// Is reports whether the target is ErrInvalidRequest.
func (e *ValidationError) Is(target error) bool {
	return target == ErrInvalidRequest
}

// Actor is the authenticated admin driving a conversation.
type Actor struct {
	UserID   int    `json:"userId"`
	Username string `json:"username,omitempty"`
	Role     string `json:"role,omitempty"`
}

// Conversation is one owned thread. LastSeq is the per-conversation event
// sequence the store advances transactionally on every appended event.
// Running and Pending are list-only flags the history shows without
// opening the thread; they stay false on every other surface.
type Conversation struct {
	ID            int64     `json:"id"`
	OwnerID       int       `json:"ownerId"`
	Title         string    `json:"title"`
	Status        string    `json:"status"`
	CreatedAt     time.Time `json:"createdAt"`
	UpdatedAt     time.Time `json:"updatedAt"`
	LastMessageAt time.Time `json:"lastMessageAt"`
	LastSeq       int64     `json:"lastSeq"`
	Running       bool      `json:"running"`
	Pending       bool      `json:"pending"`
}

// ConversationFlags carries one conversation's list flags (see
// Conversation.Running and Conversation.Pending) without loading its
// messages or proposals. Only conversations with a flag set are
// returned.
type ConversationFlags struct {
	ConversationID int64 `json:"conversationId"`
	Running        bool  `json:"running"`
	Pending        bool  `json:"pending"`
}

// TraceEntry is one line of the tool trace shown beside a reply: a status
// line from the model or a tool call.
type TraceEntry struct {
	Kind       string    `json:"kind"`
	Tool       string    `json:"tool,omitempty"`
	Text       string    `json:"text"`
	At         time.Time `json:"at"`
	DurationMs int64     `json:"durationMs,omitempty"`
	Status     string    `json:"status,omitempty"`
}

// Message is one entry in a conversation, from the owner or the assistant.
type Message struct {
	ID               int64           `json:"id"`
	ConversationID   int64           `json:"conversationId"`
	Role             string          `json:"role"`
	Text             string          `json:"text"`
	State            string          `json:"state"`
	PageContext      string          `json:"pageContext,omitempty"`
	Trace            []TraceEntry    `json:"trace,omitempty"`
	ErrorCode        string          `json:"errorCode,omitempty"`
	ErrorMessage     string          `json:"errorMessage,omitempty"`
	PromptTokens     int             `json:"promptTokens"`
	CompletionTokens int             `json:"completionTokens"`
	ClientMessageID  string          `json:"clientMessageId,omitempty"`
	Context          json.RawMessage `json:"context,omitempty"`
	CreatedAt        time.Time       `json:"createdAt"`
}

// Proposal is a change the assistant suggests. Nothing runs until the owner
// confirms, clicks a follow-up, or clicks undo; every applied proposal
// keeps its arguments, outcome, and undo payload for the audit trail.
type Proposal struct {
	ID             int64           `json:"id"`
	ConversationID int64           `json:"conversationId"`
	MessageID      int64           `json:"messageId"`
	Kind           string          `json:"kind"`
	Title          string          `json:"title"`
	Summary        string          `json:"summary,omitempty"`
	Changes        json.RawMessage `json:"changes,omitempty"`
	Preview        json.RawMessage `json:"preview,omitempty"`
	Risk           string          `json:"risk,omitempty"`
	State          string          `json:"state"`
	// Stage is the live apply stage (queued, working, validating, …)
	// published on proposal events while state is applying. It is
	// transient: the store does not persist it, so a reloaded card
	// starts again from the queued step.
	Stage        string          `json:"stage,omitempty"`
	Arguments    json.RawMessage `json:"arguments,omitempty"`
	Fingerprint  string          `json:"fingerprint,omitempty"`
	JobID        string          `json:"jobId,omitempty"`
	Result       json.RawMessage `json:"result,omitempty"`
	Undo         json.RawMessage `json:"undo,omitempty"`
	Followups    json.RawMessage `json:"followups,omitempty"`
	ConfirmedBy  int             `json:"confirmedBy"`
	ErrorCode    string          `json:"errorCode,omitempty"`
	ErrorMessage string          `json:"errorMessage,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	DecidedAt    time.Time       `json:"decidedAt"`
	AppliedAt    time.Time       `json:"appliedAt"`
}

// Event is one stored stream entry. Seq increases per conversation and is
// the resume point for the SSE stream and the polling fallback.
type Event struct {
	Seq            int64           `json:"seq"`
	ConversationID int64           `json:"conversationId"`
	Type           string          `json:"type"`
	Payload        json.RawMessage `json:"payload,omitempty"`
	CreatedAt      time.Time       `json:"createdAt"`
}

// SiteBrief is what the assistant knows about the site, stored once and
// editable by the owner.
type SiteBrief struct {
	Business string `json:"business,omitempty"`
	Audience string `json:"audience,omitempty"`
	Tone     string `json:"tone,omitempty"`
	Look     string `json:"look,omitempty"`
	MustHave string `json:"mustHave,omitempty"`
	Avoid    string `json:"avoid,omitempty"`
}

// IsZero reports whether no brief has been written.
func (b SiteBrief) IsZero() bool {
	return b.Business == "" && b.Audience == "" && b.Tone == "" &&
		b.Look == "" && b.MustHave == "" && b.Avoid == ""
}

// Action is the model's request to call one tool, parsed from its action
// line. Arguments stay raw JSON; the tool validates them strictly.
type Action struct {
	Tool      string          `json:"tool"`
	Arguments json.RawMessage `json:"arguments"`
}

// TurnInput is everything one turn needs: history, the site brief, and the
// page the owner sent the message from.
type TurnInput struct {
	Actor              Actor
	ConversationID     int64
	AssistantMessageID int64
	Text               string
	PageContext        string
	History            []Message
	// HistoryProposals are the change proposals owned by history
	// assistant messages, in history order; the turn runner replays
	// each one's action line after its stored text.
	HistoryProposals []Proposal
	Brief            SiteBrief
	BriefExists      bool
	// Summary is the fresh site summary (active theme, post types, enabled
	// features) fetched for this turn; empty when unavailable.
	Summary json.RawMessage
	// OnTrace, when set, is called with each trace entry as the agent
	// adds it, so the service can publish it live instead of only when
	// the turn ends. Entries still land in TurnOutcome.Trace.
	OnTrace func(TraceEntry)
	// OnRoundReset, when set, is called when the agent discards a
	// round's streamed lead-in (a corrective round), so the service
	// can clear its accumulated partial instead of gluing the two
	// rounds together.
	OnRoundReset func()
}

// TurnOutcome is what the agent loop produced for one turn.
type TurnOutcome struct {
	Text             string
	Trace            []TraceEntry
	Action           *Action
	ActionInvalid    bool
	PromptTokens     int
	CompletionTokens int
}

// PlannedChange is a change tool's proposal payload, built without changing
// anything. Fingerprint pins it to the state it was planned against.
type PlannedChange struct {
	Kind        string          `json:"kind"`
	Title       string          `json:"title"`
	Summary     string          `json:"summary,omitempty"`
	Changes     json.RawMessage `json:"changes,omitempty"`
	Preview     json.RawMessage `json:"preview,omitempty"`
	Risk        string          `json:"risk,omitempty"`
	Fingerprint string          `json:"fingerprint,omitempty"`
	Undo        json.RawMessage `json:"undo,omitempty"`
}

// ApplyOutcome is what running a confirmed change produced: a label for the
// card, an optional link, the stored result, an undo payload, and optional
// one-click follow-ups.
type ApplyOutcome struct {
	Label     string          `json:"label,omitempty"`
	Link      string          `json:"link,omitempty"`
	Result    json.RawMessage `json:"result,omitempty"`
	Undo      json.RawMessage `json:"undo,omitempty"`
	Followups json.RawMessage `json:"followups,omitempty"`
}

// ToolDescriptor describes one catalog tool for the system prompt.
type ToolDescriptor struct {
	Name    string          `json:"name"`
	Purpose string          `json:"purpose"`
	Kind    string          `json:"kind"`
	Risk    string          `json:"risk,omitempty"`
	Example json.RawMessage `json:"example,omitempty"`
	UsesAI  bool            `json:"usesAi,omitempty"`
}

// ConversationDetail is the panel payload for one conversation: the thread,
// its messages, its proposals, and the last event seq. Messages is one
// page ending at the newest message (or starting before the before cursor);
// HasMore reports whether an earlier page exists.
type ConversationDetail struct {
	Conversation *Conversation `json:"conversation"`
	Messages     []*Message    `json:"messages"`
	Proposals    []*Proposal   `json:"proposals"`
	LastSeq      int64         `json:"lastSeq"`
	HasMore      bool          `json:"hasMore"`
}

// Status is the GET /assistant payload.
type Status struct {
	Enabled                 bool `json:"enabled"`
	MaxReadRounds           int  `json:"maxReadRounds"`
	MaxContextMessages      int  `json:"maxContextMessages"`
	DailyTokens             int  `json:"dailyTokens"`
	TodayTokens             int  `json:"todayTokens"`
	PendingProposals        int  `json:"pendingProposals"`
	HasSiteBrief            bool `json:"hasSiteBrief"`
	MaxConversationsPerUser int  `json:"maxConversationsPerUser"`
	SendsPerMinute          int  `json:"sendsPerMinute"`
}

// Config is the effective assistant configuration after the composition
// root resolves the assistant settings.
type Config struct {
	Enabled                 bool
	MaxReadRounds           int
	MaxContextMessages      int
	DailyTokens             int
	MaxConversationsPerUser int
	SendsPerMinute          int
}

// EffectiveMaxContextMessages returns the configured history window,
// falling back to the default when unset or non-positive.
func (c Config) EffectiveMaxContextMessages() int {
	if c.MaxContextMessages <= 0 {
		return DefaultMaxContextMessages
	}
	return c.MaxContextMessages
}

// EffectiveMaxConversationsPerUser returns the configured conversation cap,
// falling back to the default when unset or non-positive.
func (c Config) EffectiveMaxConversationsPerUser() int {
	if c.MaxConversationsPerUser <= 0 {
		return DefaultMaxConversationsPerUser
	}
	return c.MaxConversationsPerUser
}
