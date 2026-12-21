package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

// contentStatusDraft is the only status an undo may delete.
const contentStatusDraft = "draft"

func contentExcerpt(text string, max int) string {
	runes := []rune(text)
	if len(runes) <= max {
		return text
	}
	return string(runes[:max])
}

func validateDraft(parsed draftArgs) (draftArgs, error) {
	parsed.Title = strings.TrimSpace(parsed.Title)
	parsed.PostType = strings.TrimSpace(parsed.PostType)
	if parsed.PostType == "" {
		parsed.PostType = "post"
	}
	if parsed.Title == "" || len([]rune(parsed.Title)) > 300 {
		return draftArgs{}, invalidf("title is required and must be at most 300 characters")
	}
	if strings.TrimSpace(parsed.Content) == "" {
		return draftArgs{}, invalidf("content is required")
	}
	return parsed, nil
}

type draftArgs struct {
	Title           string `json:"title"`
	Content         string `json:"content"`
	PostType        string `json:"postType"`
	MetaDescription string `json:"metaDescription"`
}

// contentSearchTool is the read tool content.search.
type contentSearchTool struct {
	port ContentPort
}

func (t *contentSearchTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "content.search",
		Purpose: "Search content by title and body text.",
		Kind:    "read",
		Example: json.RawMessage(`{"query":"candle care","limit":10}`),
	}
}

// Run searches content.
func (t *contentSearchTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		Query string `json:"query"`
		Limit int    `json:"limit"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	parsed.Query = strings.TrimSpace(parsed.Query)
	if parsed.Query == "" {
		return nil, invalidf("query is required")
	}
	limit := parsed.Limit
	if limit <= 0 {
		limit = 10
	}
	if limit > 25 {
		limit = 25
	}
	items, err := t.port.Search(ctx, parsed.Query, limit)
	if err != nil {
		return nil, err
	}
	if items == nil {
		items = []ContentInfo{}
	}
	return marshalChanges(items), nil
}

// contentGetTool is the read tool content.get.
type contentGetTool struct {
	port ContentPort
}

func (t *contentGetTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "content.get",
		Purpose: "Read one content item by ID.",
		Kind:    "read",
		Example: json.RawMessage(`{"id":42}`),
	}
}

// Run returns one content item.
func (t *contentGetTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		ID int `json:"id"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	if parsed.ID <= 0 {
		return nil, invalidf("id must be positive")
	}
	info, err := t.port.Get(ctx, parsed.ID)
	if err != nil {
		return nil, err
	}
	return marshalChanges(info), nil
}

// contentCreateDraftTool is the change tool content.create_draft.
type contentCreateDraftTool struct {
	port ContentPort
}

func (t *contentCreateDraftTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "content.create_draft",
		Purpose: "Create a new draft post. Drafts are never published automatically.",
		Kind:    "change",
		Risk:    assistantdomain.RiskLow,
		Example: json.RawMessage(`{"title":"Spring candles","content":"Our spring range is here.","postType":"post"}`),
	}
}

// Plan validates the draft without creating it.
func (t *contentCreateDraftTool) Plan(_ context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed draftArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	parsed, err := validateDraft(parsed)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Kind:        "content.create_draft",
		Title:       "Draft: " + parsed.Title,
		Summary:     fmt.Sprintf("Creates an unpublished %s draft.", parsed.PostType),
		Changes:     marshalChanges([]map[string]any{{"action": "create_draft", "title": parsed.Title, "postType": parsed.PostType, "content": contentExcerpt(parsed.Content, 500)}}),
		Preview:     marshalChanges(map[string]any{"title": parsed.Title, "content": contentExcerpt(parsed.Content, 500)}),
		Risk:        assistantdomain.RiskLow,
		Fingerprint: fingerprintHash("content:", parsed.Title, parsed.PostType),
	}, nil
}

// Fingerprint derives from the draft's identity fields.
func (t *contentCreateDraftTool) Fingerprint(_ context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	var parsed draftArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return "", err
	}
	parsed, err := validateDraft(parsed)
	if err != nil {
		return "", err
	}
	return fingerprintHash("content:", parsed.Title, parsed.PostType), nil
}

// Apply creates the draft and links to the editor.
func (t *contentCreateDraftTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed draftArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	parsed, err := validateDraft(parsed)
	if err != nil {
		return Outcome{}, err
	}
	info, err := t.port.CreateDraft(ctx, actor, DraftRequest(parsed))
	if err != nil {
		return Outcome{}, err
	}
	undo := marshalChanges(map[string]any{"contentId": info.ID})
	return Outcome{
		Label:  "Draft created: " + info.Title,
		Link:   fmt.Sprintf("/admin/content/%d/edit", info.ID),
		Result: marshalChanges(map[string]any{"contentId": info.ID, "slug": info.Slug}),
		Undo:   undo,
	}, nil
}

// Undo deletes the created draft.
func (t *contentCreateDraftTool) Undo(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	id, ok := resultInt(proposal.Result, "contentId")
	if !ok {
		id, ok = resultInt(proposal.Undo, "contentId")
	}
	if !ok {
		return Outcome{}, invalidf("created draft id is missing")
	}
	// The delete is a hard delete, so refuse anything that is no longer
	// a draft: the id may have been published (or reused) since apply.
	info, err := t.port.Get(ctx, id)
	if err != nil {
		return Outcome{}, err
	}
	if info.Status != contentStatusDraft {
		return Outcome{}, invalidf("content %d is no longer a draft and cannot be undone", id)
	}
	if err := t.port.DeleteContent(ctx, actor, id); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: "Draft deleted"}, nil
}
