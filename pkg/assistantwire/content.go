package assistantwire

import (
	"context"
	"fmt"

	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
)

func contentInfo(item *kernelcontent.Content) assistanttools.ContentInfo {
	return assistanttools.ContentInfo{
		ID:       item.ID,
		Title:    item.Title,
		Slug:     item.Slug,
		Status:   string(item.Status),
		PostType: item.PostType,
	}
}

var _ assistanttools.ContentPort = (*AssistantContentPort)(nil)

// AssistantContentPort adapts the content service to the assistant's
// content tools.
type AssistantContentPort struct {
	service ContentService
	convert MarkdownConverter
}

// Search searches content visible to the assistant.
func (p *AssistantContentPort) Search(
	ctx context.Context,
	query string,
	limit int,
) ([]assistanttools.ContentInfo, error) {
	items, err := p.service.ListByCursor(ctx, 0, limit, 0, kernelcontent.ContentFilters{
		Search: query,
		Limit:  limit,
	})
	if err != nil {
		return nil, err
	}
	out := make([]assistanttools.ContentInfo, 0, len(items))
	for _, item := range items {
		out = append(out, contentInfo(item))
	}
	return out, nil
}

// Get returns one content item by ID.
func (p *AssistantContentPort) Get(ctx context.Context, id int) (assistanttools.ContentInfo, error) {
	item, err := p.service.GetByID(ctx, id)
	if err != nil {
		return assistanttools.ContentInfo{}, err
	}
	return contentInfo(item), nil
}

// CreateDraft creates an unpublished draft as the acting admin. Model
// text is always Markdown: a stray "<" must not relabel it as raw HTML.
// Like the content handlers, the Markdown is converted to TipTap JSON on
// write and stored with the markdown format. Without a converter the
// draft cannot be stored in a renderable shape (format markdown means
// "converted to TipTap on write"), so it refuses with a validation
// error instead of storing raw text the renderer would read as TipTap.
func (p *AssistantContentPort) CreateDraft(
	ctx context.Context,
	actor assistantdomain.Actor,
	req assistanttools.DraftRequest,
) (assistanttools.ContentInfo, error) {
	if p.convert == nil {
		return assistanttools.ContentInfo{}, &assistantdomain.ValidationError{Message: "drafts are not available on this site"}
	}
	converted, err := p.convert(req.Content)
	if err != nil {
		return assistanttools.ContentInfo{}, fmt.Errorf("failed to convert draft markdown: %w", err)
	}
	postType := req.PostType
	if postType == "" {
		postType = "post"
	}
	created, err := p.service.Create(ctx, assistantPrincipal(actor), kernelcontent.CreateContentRequest{
		Title:           req.Title,
		Content:         converted,
		Status:          kernelcontent.StatusDraft,
		Format:          kernelcontent.FormatMarkdown,
		PostType:        postType,
		MetaDescription: req.MetaDescription,
	})
	if err != nil {
		return assistanttools.ContentInfo{}, err
	}
	return contentInfo(created), nil
}

// DeleteContent deletes one content item as the acting admin.
func (p *AssistantContentPort) DeleteContent(ctx context.Context, actor assistantdomain.Actor, id int) error {
	return p.service.DeleteContent(ctx, id, assistantPrincipal(actor))
}

// NewAssistantContentPort builds the content port over the content
// service. convert turns the model's Markdown into the stored body;
// a nil convert leaves reads working and refuses draft creation.
func NewAssistantContentPort(service ContentService, convert MarkdownConverter) *AssistantContentPort {
	return &AssistantContentPort{
		service: service,
		convert: convert,
	}
}
