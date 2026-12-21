package assistant

import (
	"context"
	"encoding/json"
	"time"
)

// Repository is the persistence port for conversations, messages,
// proposals, events, and the site brief. AppendEvent assigns the next
// per-conversation seq inside one transaction that also advances the
// conversation's last_seq column — the portable way to get a monotonic
// sequence on all three drivers.
//
// Ownership: every value a Repository returns is a fresh copy owned by
// the caller, and values passed in are copied on write. An implementation
// must never retain a caller's pointer or hand out a pointer to shared
// stored state, so concurrent callers — a running turn mutating its
// message while a stop request reads and updates its own copy — never
// share memory; the store serializes the writes.
type Repository interface {
	CreateConversation(ctx context.Context, conv *Conversation) error
	ListConversations(ctx context.Context, ownerID int) ([]*Conversation, error)
	// ListConversationFlags returns the Running/Pending flags for one
	// owner's conversations that have either set, computed in the
	// store so listing the history loads no message or proposal rows.
	ListConversationFlags(ctx context.Context, ownerID int) ([]*ConversationFlags, error)
	GetConversation(ctx context.Context, id int64) (*Conversation, error)
	UpdateConversation(ctx context.Context, conv *Conversation) error
	DeleteConversation(ctx context.Context, id int64) error

	CreateMessage(ctx context.Context, msg *Message) error
	GetMessage(ctx context.Context, id int64) (*Message, error)
	UpdateMessage(ctx context.Context, msg *Message) error
	// UpdateMessageIfState writes the message only while its stored state
	// still equals expectedState, reporting whether the write landed. It
	// stops a stop request racing a completed reply from overwriting the
	// terminal state.
	UpdateMessageIfState(ctx context.Context, msg *Message, expectedState string) (bool, error)
	ListMessages(ctx context.Context, conversationID int64, limit int) ([]*Message, error)
	// ListMessagesBefore returns the newest limit messages with an ID
	// below beforeID (from the newest message when beforeID is not
	// positive), in chronological order.
	ListMessagesBefore(ctx context.Context, conversationID int64, beforeID int64, limit int) ([]*Message, error)
	ListMessagesAfter(ctx context.Context, conversationID int64, afterID int64) ([]*Message, error)
	FindMessageByClientID(ctx context.Context, conversationID int64, clientMessageID string) (*Message, error)
	HasActiveTurn(ctx context.Context, conversationID int64) (bool, error)

	CreateProposal(ctx context.Context, proposal *Proposal) error
	GetProposal(ctx context.Context, id int64) (*Proposal, error)
	UpdateProposal(ctx context.Context, proposal *Proposal) error
	// UpdateProposalIfState writes the proposal only while its stored state
	// still equals expectedState, reporting whether the write landed. It is
	// the guard that stops two racing confirms (or a late job) from moving
	// or overwriting a proposal twice.
	UpdateProposalIfState(ctx context.Context, proposal *Proposal, expectedState string) (bool, error)
	ListProposalsByOwner(ctx context.Context, ownerID int) ([]*Proposal, error)
	// ListStuckMessages returns assistant messages left pending or running,
	// for the startup sweep after a restart loses the in-memory jobs.
	ListStuckMessages(ctx context.Context) ([]*Message, error)
	// ListApplyingProposals returns proposals left applying, for the same
	// startup sweep.
	ListApplyingProposals(ctx context.Context) ([]*Proposal, error)

	AppendEvent(ctx context.Context, event *Event) error
	ListEvents(ctx context.Context, conversationID int64, afterSeq int64) ([]*Event, error)

	GetSiteBrief(ctx context.Context) (*SiteBrief, error)
	PutSiteBrief(ctx context.Context, brief SiteBrief, updatedBy int) error
	DeleteSiteBrief(ctx context.Context) error

	CountTodayTokens(ctx context.Context, dayStart time.Time) (int, error)
	CountPendingProposals(ctx context.Context, ownerID int) (int, error)

	DeleteByUserID(ctx context.Context, userID int) error
}

// TurnRunner runs one assistant turn: model calls, read tools, and at most
// one change action. The agent package implements it; onDelta receives
// streamed reply text.
type TurnRunner interface {
	RunTurn(ctx context.Context, input TurnInput, onDelta func(string)) (TurnOutcome, error)
}

// Catalog looks tools up and runs their plan/apply/undo halves. The tools
// package's registry implements it over the narrow per-group ports.
type Catalog interface {
	Descriptors() []ToolDescriptor
	Descriptor(name string) (ToolDescriptor, bool)
	RunRead(ctx context.Context, actor Actor, name string, args json.RawMessage) (json.RawMessage, error)
	PlanChange(ctx context.Context, actor Actor, name string, args json.RawMessage) (PlannedChange, error)
	CurrentFingerprint(ctx context.Context, actor Actor, proposal Proposal) (string, error)
	ApplyChange(ctx context.Context, actor Actor, proposal Proposal) (ApplyOutcome, error)
	UndoChange(ctx context.Context, actor Actor, proposal Proposal) (ApplyOutcome, error)
	ApplyFollowUp(ctx context.Context, actor Actor, proposal Proposal, action string) (ApplyOutcome, error)
}

// Publisher receives stored events for live delivery. The API hub is the
// in-memory implementation; a multi-instance host falls back to polling.
type Publisher interface {
	Publish(event Event)
}
