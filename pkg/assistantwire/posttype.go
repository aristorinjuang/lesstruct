package assistantwire

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"

	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
)

// postTypeAdapterError maps the posttype domain's sentinels onto the
// validation errors the assistant tools show the owner verbatim: every
// refusal names the fixable problem (the slug is taken, the type is
// read-only, the count that blocks the change), never an internal
// detail. Every other error passes through unchanged.
func postTypeAdapterError(err error, slug string) error {
	var hasContent *posttype.HasContentError
	var referenced *posttype.ReferencedError
	switch {
	case errors.Is(err, posttype.ErrPostTypeExists):
		return &assistantdomain.ValidationError{Message: fmt.Sprintf("a post type with slug %q already exists", slug)}
	case errors.Is(err, posttype.ErrPostTypeReserved):
		return &assistantdomain.ValidationError{Message: fmt.Sprintf("post type slug %q is reserved; choose another slug", slug)}
	case errors.Is(err, posttype.ErrPostTypeReadOnly):
		return &assistantdomain.ValidationError{Message: fmt.Sprintf("post type %q is read-only: only runtime-created types can be changed", slug)}
	case errors.Is(err, posttype.ErrPostTypeRuntimeDisabled):
		return &assistantdomain.ValidationError{Message: "runtime post types are not enabled on this site"}
	case errors.Is(err, posttype.ErrPostTypeNotFound):
		return &assistantdomain.ValidationError{Message: fmt.Sprintf("post type %q not found", slug)}
	case errors.Is(err, posttype.ErrPostTypeChanged):
		return &assistantdomain.ValidationError{Message: fmt.Sprintf("post type %q changed since plan; try again", slug)}
	case errors.Is(err, posttype.ErrPostTypeCountUnavailable):
		return &assistantdomain.ValidationError{Message: "could not count the posts for this post type; try again"}
	case errors.As(err, &hasContent):
		return &assistantdomain.ValidationError{Message: hasContent.Error()}
	case errors.As(err, &referenced):
		return &assistantdomain.ValidationError{Message: referenced.Error()}
	case errors.Is(err, posttype.ErrTooManyPostTypes),
		errors.Is(err, posttype.ErrTooManyPostTypeFields),
		errors.Is(err, posttype.ErrTooManyRuntimePostTypeFields),
		errors.Is(err, posttype.ErrInvalidPostTypeName),
		errors.Is(err, posttype.ErrInvalidPostTypeSlug),
		errors.Is(err, posttype.ErrInvalidSupports),
		errors.Is(err, posttype.ErrInvalidPostTypeDescription),
		errors.Is(err, posttype.ErrInvalidPostTypeNameID),
		errors.Is(err, posttype.ErrInvalidPostTypeDescriptionID),
		errors.Is(err, customfield.ErrFieldNameRequired),
		errors.Is(err, customfield.ErrFieldSlugInvalid),
		errors.Is(err, customfield.ErrFieldTypeInvalid),
		errors.Is(err, customfield.ErrSelectRequiresOpts),
		errors.Is(err, customfield.ErrSelectEmptyOption),
		errors.Is(err, customfield.ErrNumberMinGTMax),
		errors.Is(err, customfield.ErrNumberRangeInvalidType),
		errors.Is(err, customfield.ErrMaxLengthInvalid),
		errors.Is(err, customfield.ErrMaxItemsInvalid),
		errors.Is(err, customfield.ErrDuplicateFieldSlug):
		return &assistantdomain.ValidationError{Message: err.Error()}
	default:
		return err
	}
}

func postTypeFieldInfos(fields []customfield.FieldSchema) []assistanttools.FieldInfo {
	// An empty list stays an explicit empty list, never nil: the
	// projection JSON (and with it the update-undo payload) must
	// distinguish "the type has no fields" from "fields omitted",
	// which the domain reads as keep-current.
	if len(fields) == 0 {
		return []assistanttools.FieldInfo{}
	}
	out := make([]assistanttools.FieldInfo, 0, len(fields))
	for _, field := range fields {
		out = append(out, assistanttools.FieldInfo{
			Name:      field.Name,
			Slug:      field.Slug,
			Type:      string(field.Type),
			Required:  field.Required,
			Options:   field.Options,
			Min:       field.Min,
			Max:       field.Max,
			MaxLength: field.MaxLength,
			MaxItems:  field.MaxItems,
		})
	}
	return out
}

func postTypeInfoOf(pt posttype.PostType) assistanttools.PostTypeInfo {
	return assistanttools.PostTypeInfo{
		Name:          pt.Name,
		Slug:          pt.Slug,
		Description:   pt.Description,
		NameID:        pt.NameID,
		DescriptionID: pt.DescriptionID,
		Supports:      pt.Supports,
		Fields:        postTypeFieldInfos(pt.Fields),
		SystemFields:  postTypeFieldInfos(pt.SystemFields),
		Hidden:        pt.Hidden,
		Source:        string(pt.Source),
	}
}

func postTypeFields(infos []assistanttools.FieldInfo) []customfield.FieldSchema {
	// A nil list stays nil (the domain keeps the stored fields on an
	// update that omits them); an explicit empty list stays empty (the
	// caller really is removing every field).
	if infos == nil {
		return nil
	}
	out := make([]customfield.FieldSchema, 0, len(infos))
	for _, info := range infos {
		out = append(out, customfield.FieldSchema{
			Name:      info.Name,
			Slug:      info.Slug,
			Type:      customfield.FieldType(info.Type),
			Required:  info.Required,
			Options:   info.Options,
			Min:       info.Min,
			Max:       info.Max,
			MaxLength: info.MaxLength,
			MaxItems:  info.MaxItems,
		})
	}
	return out
}

func postTypeOf(info assistanttools.PostTypeInfo) posttype.PostType {
	return posttype.PostType{
		Name:          info.Name,
		Slug:          info.Slug,
		Description:   info.Description,
		NameID:        info.NameID,
		DescriptionID: info.DescriptionID,
		Supports:      info.Supports,
		Fields:        postTypeFields(info.Fields),
		SystemFields:  postTypeFields(info.SystemFields),
		Hidden:        info.Hidden,
	}
}

var _ assistanttools.PostTypePort = (*AssistantPostTypePort)(nil)

// AssistantPostTypePort adapts the posttypes registry service to the
// assistant's post type tools. Refusals keep their reason (see
// postTypeAdapterError); content counts come from the host's content
// counter.
type AssistantPostTypePort struct {
	service *posttype.Service
	counter PostTypeContentCounter
}

// List returns every registered post type by slug.
func (p *AssistantPostTypePort) List(ctx context.Context) ([]assistanttools.PostTypeInfo, error) {
	types := p.service.GetAll()
	out := make([]assistanttools.PostTypeInfo, 0, len(types))
	for _, pt := range types {
		out = append(out, postTypeInfoOf(pt))
	}
	slices.SortFunc(out, func(a assistanttools.PostTypeInfo, b assistanttools.PostTypeInfo) int {
		return strings.Compare(a.Slug, b.Slug)
	})
	return out, nil
}

// Get returns one post type by slug.
func (p *AssistantPostTypePort) Get(ctx context.Context, slug string) (assistanttools.PostTypeInfo, error) {
	pt, err := p.service.GetBySlug(slug)
	if err != nil {
		return assistanttools.PostTypeInfo{}, postTypeAdapterError(err, slug)
	}
	return postTypeInfoOf(pt), nil
}

// CountByPostType counts content of one type through the counter. A
// failed count (a scan timeout on a very large type, say) becomes the
// validation error the tool shows verbatim, never a raw storage error.
// A missing counter (the posttypes module disabled, so its wire step
// never ran) can never succeed on retry, so it names that instead.
func (p *AssistantPostTypePort) CountByPostType(ctx context.Context, slug string) (int, error) {
	if p.counter == nil {
		return 0, &assistantdomain.ValidationError{Message: "post type runtime is not available"}
	}
	count, err := p.counter.CountByPostType(slug)
	if err != nil {
		return 0, &assistantdomain.ValidationError{Message: "could not count the posts for this post type; try again"}
	}
	return count, nil
}

// CountFieldValues returns the counter's one-scan per-field value
// counts for one post type, keyed by field slug. A failed count
// becomes the same owner-safe validation error as CountByPostType,
// as does a missing counter.
func (p *AssistantPostTypePort) CountFieldValues(ctx context.Context, slug string) (map[string]int, error) {
	if p.counter == nil {
		return nil, &assistantdomain.ValidationError{Message: "post type runtime is not available"}
	}
	counts, err := p.counter.CountFieldValues(slug)
	if err != nil {
		return nil, &assistantdomain.ValidationError{Message: "could not count the posts for this post type; try again"}
	}
	return counts, nil
}

// ValidateCreate runs the domain's create refusals without persisting.
func (p *AssistantPostTypePort) ValidateCreate(ctx context.Context, info assistanttools.PostTypeInfo) error {
	if err := p.service.ValidateCreate(postTypeOf(info)); err != nil {
		return postTypeAdapterError(err, info.Slug)
	}
	return nil
}

// ValidateUpdate runs the domain's update refusals without persisting.
func (p *AssistantPostTypePort) ValidateUpdate(ctx context.Context, slug string, info assistanttools.PostTypeInfo) error {
	if err := p.service.ValidateUpdate(slug, postTypeOf(info)); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// ValidateDelete runs the domain's delete refusals (content still
// present, configuration still naming the slug) without deleting.
func (p *AssistantPostTypePort) ValidateDelete(ctx context.Context, slug string) error {
	if err := p.service.ValidateDelete(slug); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// Create persists and registers one runtime post type.
func (p *AssistantPostTypePort) Create(ctx context.Context, info assistanttools.PostTypeInfo) (assistanttools.PostTypeInfo, error) {
	created, err := p.service.Create(postTypeOf(info))
	if err != nil {
		return assistanttools.PostTypeInfo{}, postTypeAdapterError(err, info.Slug)
	}
	return postTypeInfoOf(created), nil
}

// Update replaces one runtime post type's definition.
func (p *AssistantPostTypePort) Update(ctx context.Context, slug string, info assistanttools.PostTypeInfo) (assistanttools.PostTypeInfo, error) {
	updated, err := p.service.Update(slug, postTypeOf(info))
	if err != nil {
		return assistanttools.PostTypeInfo{}, postTypeAdapterError(err, slug)
	}
	return postTypeInfoOf(updated), nil
}

// Delete removes one runtime post type.
func (p *AssistantPostTypePort) Delete(ctx context.Context, slug string) error {
	if err := p.service.Delete(slug); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// NewAssistantPostTypePort builds the post type port over the registry
// service and the host's content counter.
func NewAssistantPostTypePort(service *posttype.Service, counter PostTypeContentCounter) *AssistantPostTypePort {
	return &AssistantPostTypePort{
		service: service,
		counter: counter,
	}
}
