package assistantwire

import (
	"context"
	"fmt"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	commentdomain "github.com/aristorinjuang/lesstruct/modules/comments/domain"
)

func commentInfo(comment *commentdomain.Comment) assistanttools.CommentInfo {
	return assistanttools.CommentInfo{
		ID:        comment.ID,
		ContentID: comment.ContentID,
		Author:    comment.Author,
		Text:      comment.Comment,
		Status:    string(comment.Status),
	}
}

var _ assistanttools.CommentPort = (*AssistantCommentPort)(nil)

// AssistantCommentPort adapts the comment service to the assistant's
// comment tools.
type AssistantCommentPort struct {
	service *commentdomain.Service
}

// List returns comments in one moderation status (pending by default).
func (p *AssistantCommentPort) List(ctx context.Context, status string) ([]assistanttools.CommentInfo, error) {
	if status == "" {
		status = string(commentdomain.CommentStatusPending)
	}
	comments, err := p.service.GetCommentsByStatus(ctx, commentdomain.CommentStatus(status))
	if err != nil {
		return nil, err
	}
	out := make([]assistanttools.CommentInfo, 0, len(comments))
	for _, comment := range comments {
		out = append(out, commentInfo(comment))
	}
	return out, nil
}

// Get returns one comment by ID.
func (p *AssistantCommentPort) Get(ctx context.Context, id int) (assistanttools.CommentInfo, error) {
	comment, err := p.service.GetComment(ctx, id)
	if err != nil {
		return assistanttools.CommentInfo{}, err
	}
	return commentInfo(comment), nil
}

// Reply posts the owner's reply and approves it so it is public.
func (p *AssistantCommentPort) Reply(
	ctx context.Context,
	actor assistantdomain.Actor,
	contentID int,
	text string,
) (assistanttools.CommentInfo, error) {
	created, err := p.service.SubmitComment(ctx, contentID, assistantPrincipal(actor), commentdomain.CreateCommentRequest{Comment: text})
	if err != nil {
		return assistanttools.CommentInfo{}, err
	}
	if err := p.service.ApproveComment(ctx, created.ID); err != nil {
		// Remove the just-posted reply so a retry does not post a second
		// one alongside the pending orphan.
		_ = p.service.DeleteComment(ctx, created.ID)
		return assistanttools.CommentInfo{}, fmt.Errorf("reply posted but approval failed: %w", err)
	}
	created.Status = commentdomain.CommentStatusApproved
	return commentInfo(created), nil
}

// DeleteComment removes one comment.
func (p *AssistantCommentPort) DeleteComment(ctx context.Context, id int) error {
	return p.service.DeleteComment(ctx, id)
}

// SetStatus moves one comment to a moderation status.
func (p *AssistantCommentPort) SetStatus(ctx context.Context, id int, status string) error {
	return p.service.UpdateCommentStatus(ctx, id, commentdomain.CommentStatus(status))
}

// NewAssistantCommentPort builds the comment port over the comment service.
func NewAssistantCommentPort(service *commentdomain.Service) *AssistantCommentPort {
	return &AssistantCommentPort{service: service}
}
