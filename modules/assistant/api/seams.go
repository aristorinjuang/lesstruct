package api

import (
	"context"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

// Service is the narrow slice of assistant operations the handlers depend
// on. *assistantdomain.Service satisfies it.
type Service interface {
	Status(ctx context.Context, actor assistantdomain.Actor) (assistantdomain.Status, error)
	CreateConversation(ctx context.Context, actor assistantdomain.Actor, title string) (*assistantdomain.Conversation, error)
	ListConversations(ctx context.Context, actor assistantdomain.Actor) ([]*assistantdomain.Conversation, error)
	GetConversation(ctx context.Context, actor assistantdomain.Actor, conversationID int64, beforeID int64) (*assistantdomain.ConversationDetail, error)
	UpdateConversation(ctx context.Context, actor assistantdomain.Actor, conversationID int64, title string, status string) (*assistantdomain.Conversation, error)
	DeleteConversation(ctx context.Context, actor assistantdomain.Actor, conversationID int64) error
	StartTurn(ctx context.Context, actor assistantdomain.Actor, conversationID int64, text string, pageContext string, clientMessageID string) (*assistantdomain.Message, *assistantdomain.Message, bool, error)
	RunTurn(ctx context.Context, actor assistantdomain.Actor, conversationID int64, messageID int64) error
	StopTurn(ctx context.Context, actor assistantdomain.Actor, messageID int64) error
	FailAssistantMessage(ctx context.Context, actor assistantdomain.Actor, conversationID int64, messageID int64, code string, message string) error
	EventsAfter(ctx context.Context, actor assistantdomain.Actor, conversationID int64, afterSeq int64) ([]*assistantdomain.Event, error)
	GetProposal(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	ListProposals(ctx context.Context, actor assistantdomain.Actor, conversationID int64, states []string) ([]*assistantdomain.Proposal, error)
	ConfirmProposal(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	RunProposal(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	RevertProposalToProposed(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	RejectProposal(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	PrepareRetry(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	RevertRetryToFailed(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (*assistantdomain.Proposal, error)
	FollowUp(ctx context.Context, actor assistantdomain.Actor, proposalID int64, action string) (*assistantdomain.Proposal, error)
	GetSiteBrief(ctx context.Context) (assistantdomain.SiteBrief, bool, error)
	UpdateSiteBrief(ctx context.Context, actor assistantdomain.Actor, brief assistantdomain.SiteBrief) (assistantdomain.SiteBrief, error)
}

// IsAdmin is the role seam: whether a role name counts as an admin. Core
// satisfies it with the role service, so a custom role configured as
// admin counts.
type IsAdmin interface {
	IsAdmin(name string) bool
}

// JobEnqueuer starts background turn and apply jobs over the kernel job
// runner. It returns the job ID.
type JobEnqueuer interface {
	EnqueueTurn(ctx context.Context, actor assistantdomain.Actor, conversationID int64, messageID int64) (string, error)
	EnqueueApply(ctx context.Context, actor assistantdomain.Actor, proposalID int64) (string, error)
}

// Hooks carries optional host gates. Core leaves them nil; a host (for
// example a hosted edition) uses them for plan gating. A non-nil error
// refuses the operation with that error.
type Hooks struct {
	AllowTurn    func(ctx context.Context, actor assistantdomain.Actor) error
	AllowConfirm func(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) error
	// AssistantSources is host contract/grammar text prepended to the
	// system prompt (via the agent's WithSources). Core leaves it empty.
	AssistantSources string
}
