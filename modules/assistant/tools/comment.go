package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

func moderationTarget(action string) (string, string, error) {
	switch action {
	case "approve":
		return "approved", "Comment approved", nil
	case "spam":
		return "spam", "Comment marked as spam", nil
	case "pending":
		return "pending", "Comment moved to pending", nil
	default:
		return "", "", invalidf("action must be approve, spam, or pending")
	}
}

func validateReplyText(text string) error {
	text = strings.TrimSpace(text)
	if text == "" || len([]rune(text)) > 2000 {
		return invalidf("text is required and must be at most 2000 characters")
	}
	return nil
}

type moderateArgs struct {
	CommentID int    `json:"commentId"`
	Action    string `json:"action"`
}

type replyArgs struct {
	CommentID int    `json:"commentId"`
	Text      string `json:"text"`
}

// commentListTool is the read tool comment.list.
type commentListTool struct {
	port CommentPort
}

func (t *commentListTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "comment.list",
		Purpose: `List comments ({"status":"pending"} filters by moderation status), or read one comment by its id ({"commentId":17}).`,
		Kind:    "read",
		Example: json.RawMessage(`{"status":"pending"}`),
	}
}

// Run lists comments, or reads the one comment named by commentId.
func (t *commentListTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		CommentID *int    `json:"commentId"`
		Status    *string `json:"status"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	if parsed.CommentID != nil && parsed.Status != nil {
		return nil, invalidf("status must not be set when commentId is set")
	}
	if parsed.CommentID != nil {
		if *parsed.CommentID <= 0 {
			return nil, invalidf("commentId must be positive")
		}
		comment, err := t.port.Get(ctx, *parsed.CommentID)
		if err != nil {
			return nil, err
		}
		return marshalChanges(comment), nil
	}
	status := ""
	if parsed.Status != nil {
		status = strings.TrimSpace(*parsed.Status)
	}
	switch status {
	case "", "pending", "approved", "rejected", "spam":
	default:
		return nil, invalidf("status must be pending, approved, rejected, or spam")
	}
	items, err := t.port.List(ctx, status)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []CommentInfo{}
	}
	return marshalChanges(items), nil
}

// commentReplyTool is the change tool comment.reply.
type commentReplyTool struct {
	port CommentPort
}

func (t *commentReplyTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "comment.reply",
		Purpose: "Post a public reply under an existing comment. The reply is shown with the full text before posting.",
		Kind:    "change",
		Risk:    assistantdomain.RiskHigh,
		Example: json.RawMessage(`{"commentId":17,"text":"Thanks for asking — yes, we ship internationally."}`),
	}
}

// Plan quotes the full reply text and names the comment it answers.
func (t *commentReplyTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed replyArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	if parsed.CommentID <= 0 {
		return Plan{}, invalidf("commentId must be positive")
	}
	if err := validateReplyText(parsed.Text); err != nil {
		return Plan{}, err
	}
	parent, err := t.port.Get(ctx, parsed.CommentID)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Kind:    "comment.reply",
		Title:   "Reply to a comment",
		Summary: fmt.Sprintf("Posts this reply publicly under a comment by %s.", parent.Author),
		Changes: marshalChanges([]map[string]any{{
			"action":       "reply",
			"commentId":    parsed.CommentID,
			"parentAuthor": parent.Author,
			"parentText":   parent.Text,
			"text":         strings.TrimSpace(parsed.Text),
		}}),
		Risk:        assistantdomain.RiskHigh,
		Fingerprint: fmt.Sprintf("comment:%d:%s", parent.ID, parent.Status),
	}, nil
}

// Fingerprint pins the plan to the parent comment's current status.
func (t *commentReplyTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	var parsed replyArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return "", err
	}
	parent, err := t.port.Get(ctx, parsed.CommentID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("comment:%d:%s", parent.ID, parent.Status), nil
}

// Apply posts the reply.
func (t *commentReplyTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed replyArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	parent, err := t.port.Get(ctx, parsed.CommentID)
	if err != nil {
		return Outcome{}, err
	}
	created, err := t.port.Reply(ctx, actor, parent.ContentID, strings.TrimSpace(parsed.Text))
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Reply posted",
		Result: marshalChanges(map[string]any{"commentId": created.ID, "parentId": parent.ID}),
		Undo:   marshalChanges(map[string]any{"commentId": created.ID}),
	}, nil
}

// Undo deletes the posted reply.
func (t *commentReplyTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	id, ok := resultInt(proposal.Result, "commentId")
	if !ok {
		id, ok = resultInt(proposal.Undo, "commentId")
	}
	if !ok {
		return Outcome{}, invalidf("created reply id is missing")
	}
	if err := t.port.DeleteComment(ctx, id); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: "Reply removed"}, nil
}

// commentModerateTool is the change tool comment.moderate.
type commentModerateTool struct {
	port CommentPort
}

func (t *commentModerateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "comment.moderate",
		Purpose: "Approve a comment, mark it as spam, or move it back to pending.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		Example: json.RawMessage(`{"commentId":17,"action":"approve"}`),
	}
}

// Plan records the comment's current status for undo and staleness checks.
func (t *commentModerateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed moderateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	if parsed.CommentID <= 0 {
		return Plan{}, invalidf("commentId must be positive")
	}
	target, _, err := moderationTarget(parsed.Action)
	if err != nil {
		return Plan{}, err
	}
	current, err := t.port.Get(ctx, parsed.CommentID)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Kind:        "comment.moderate",
		Title:       "Moderate a comment",
		Summary:     fmt.Sprintf("Moves a comment from %s to %s.", current.Status, target),
		Changes:     marshalChanges([]map[string]any{{"action": "moderate", "commentId": parsed.CommentID, "from": current.Status, "to": target}}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: fmt.Sprintf("comment:%d:%s", current.ID, current.Status),
		Undo:        marshalChanges(map[string]any{"previousStatus": current.Status}),
	}, nil
}

// Fingerprint pins the plan to the comment's current status.
func (t *commentModerateTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	var parsed moderateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return "", err
	}
	current, err := t.port.Get(ctx, parsed.CommentID)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("comment:%d:%s", current.ID, current.Status), nil
}

// Apply moves the comment to the target status.
func (t *commentModerateTool) Apply(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed moderateArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	target, label, err := moderationTarget(parsed.Action)
	if err != nil {
		return Outcome{}, err
	}
	if err := t.port.SetStatus(ctx, parsed.CommentID, target); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  label,
		Result: marshalChanges(map[string]any{"commentId": parsed.CommentID, "status": target}),
		Undo:   proposal.Undo,
	}, nil
}

// Undo restores the status captured at plan time.
func (t *commentModerateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	previous, _ := resultField(proposal.Undo, "previousStatus")
	var parsed moderateArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	if previous == "" {
		return Outcome{}, invalidf("previous status is missing")
	}
	if err := t.port.SetStatus(ctx, parsed.CommentID, previous); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: "Comment status restored"}, nil
}
