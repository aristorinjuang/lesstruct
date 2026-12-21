// Package tools is the assistant's tool catalog: read tools that answer
// from the site, and change tools split into Plan (build the proposal,
// changing nothing), Fingerprint (pin the plan to present state), Apply,
// and Undo. Each tool sits over a narrow port an edition adapter
// satisfies; the registry presents them to the domain service as its
// Catalog port.
package tools

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"strings"
	"time"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

const (
	// maxFeedbackItems caps one revision request's feedback list,
	// mirroring the generators' ValidateFeedback contract.
	maxFeedbackItems = 20
	// maxFeedbackItemRunes caps one feedback item at 500 characters.
	maxFeedbackItemRunes = 500
	// maxBriefRunes caps a plugin or module generation description,
	// mirroring the generators' brief contract.
	maxBriefRunes = 5000
	// sourceGenerated is the provenance value the theme generator's
	// store stamps on AI-generated themes. It rides on the ThemeInfo
	// DTO because the assistant module does not import the generator.
	sourceGenerated = "generated"
)

// validateFeedback enforces the revision feedback contract (1 to
// maxFeedbackItems items, each 1 to maxFeedbackItemRunes characters once
// trimmed) and returns the trimmed copy.
func validateFeedback(feedback []string) ([]string, error) {
	if len(feedback) == 0 || len(feedback) > maxFeedbackItems {
		return nil, invalidf("feedback must list between 1 and %d changes", maxFeedbackItems)
	}
	trimmed := make([]string, 0, len(feedback))
	for _, item := range feedback {
		item = strings.TrimSpace(item)
		if item == "" || len([]rune(item)) > maxFeedbackItemRunes {
			return nil, invalidf("each feedback item must be between 1 and %d characters", maxFeedbackItemRunes)
		}
		trimmed = append(trimmed, item)
	}
	return trimmed, nil
}

func decodeStrict(args json.RawMessage, out any) error {
	if len(args) == 0 {
		args = json.RawMessage("{}")
	}
	decoder := json.NewDecoder(bytes.NewReader(args))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		return fmt.Errorf("%w: invalid arguments: %v", assistantdomain.ErrInvalidRequest, err)
	}
	var extra any
	if err := decoder.Decode(&extra); err != io.EOF {
		if err == nil {
			return fmt.Errorf("%w: invalid arguments: trailing data", assistantdomain.ErrInvalidRequest)
		}
		return fmt.Errorf("%w: invalid arguments: %v", assistantdomain.ErrInvalidRequest, err)
	}
	return nil
}

func invalidf(format string, args ...any) error {
	return &assistantdomain.ValidationError{
		Message: fmt.Sprintf(format, args...),
	}
}

func fingerprintHash(prefix string, parts ...string) string {
	sum := sha256.Sum256([]byte(strings.Join(parts, "\x00")))
	return prefix + hex.EncodeToString(sum[:])[:16]
}

func marshalChanges(changes any) json.RawMessage {
	raw, _ := json.Marshal(changes)
	return raw
}

func resultField(result json.RawMessage, field string) (string, bool) {
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(result, &decoded); err != nil {
		return "", false
	}
	raw, ok := decoded[field]
	if !ok {
		return "", false
	}
	var text string
	if err := json.Unmarshal(raw, &text); err == nil {
		return text, true
	}
	return string(raw), true
}

func resultInt(result json.RawMessage, field string) (int, bool) {
	var decoded map[string]json.RawMessage
	if err := json.Unmarshal(result, &decoded); err != nil {
		return 0, false
	}
	raw, ok := decoded[field]
	if !ok {
		return 0, false
	}
	var number int
	if err := json.Unmarshal(raw, &number); err != nil {
		return 0, false
	}
	return number, true
}

// Descriptor describes one tool for the system prompt.
type Descriptor = assistantdomain.ToolDescriptor

// Plan is a change tool's proposal payload.
type Plan = assistantdomain.PlannedChange

// Outcome is what applying (or undoing) a change produced.
type Outcome = assistantdomain.ApplyOutcome

// ReadTool is a tool that only looks things up.
type ReadTool interface {
	Descriptor() Descriptor
	Run(ctx context.Context, actor assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error)
}

// ChangeTool is a tool that changes the site, in plan/apply/undo halves.
type ChangeTool interface {
	Descriptor() Descriptor
	Plan(ctx context.Context, actor assistantdomain.Actor, args json.RawMessage) (Plan, error)
	Fingerprint(ctx context.Context, actor assistantdomain.Actor, args json.RawMessage, undo json.RawMessage) (string, error)
	Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error)
	Undo(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error)
}

// SitePort is the site facts the site tools need.
type SitePort interface {
	Summary(ctx context.Context) (json.RawMessage, error)
	GetBrief(ctx context.Context) (*assistantdomain.SiteBrief, error)
	PutBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error
}

// ThemeInfo is the theme projection the theme tools work with.
type ThemeInfo struct {
	Name      string
	Edition   string
	Source    string
	Active    bool
	CreatedAt time.Time
	Revision  int
	RevisedAt time.Time
}

// ThemeBrief is a theme generation request.
type ThemeBrief struct {
	Name        string
	Description string
	Style       string
}

// ThemePort is the installed-theme surface the theme tools need.
type ThemePort interface {
	List(ctx context.Context) ([]ThemeInfo, error)
	Get(ctx context.Context, name string) (ThemeInfo, error)
	Active(ctx context.Context) (string, error)
	Generate(ctx context.Context, actor assistantdomain.Actor, brief ThemeBrief) (ThemeInfo, error)
	Revise(ctx context.Context, actor assistantdomain.Actor, name string, feedback []string) (ThemeInfo, error)
	RestoreRevision(ctx context.Context, name string, number int) (ThemeInfo, error)
	Activate(ctx context.Context, name string) error
	Deactivate(ctx context.Context) error
	Delete(ctx context.Context, name string) error
}

// PluginInfo is the plugin projection the plugin tools work with.
type PluginInfo struct {
	Name      string
	Language  string
	Hooks     []string
	Source    string
	CreatedAt time.Time
	Revision  int
	RevisedAt time.Time
}

// PluginBrief is a plugin generation request.
type PluginBrief struct {
	Description  string
	Language     string
	Hooks        []string
	Capabilities []string
}

// PluginPort is the installed-plugin surface the plugin tools need.
type PluginPort interface {
	List(ctx context.Context) ([]PluginInfo, error)
	Get(ctx context.Context, name string) (PluginInfo, error)
	Built(ctx context.Context, name string) (bool, error)
	ValidateBrief(ctx context.Context, brief PluginBrief) error
	Generate(ctx context.Context, actor assistantdomain.Actor, brief PluginBrief) (PluginInfo, error)
	Revise(ctx context.Context, actor assistantdomain.Actor, name string, feedback []string) (PluginInfo, error)
	RestoreRevision(ctx context.Context, name string, number int) (PluginInfo, error)
	Delete(ctx context.Context, name string) error
}

// ModuleInfo is the module projection the module tools work with.
type ModuleInfo struct {
	Name      string
	Surfaces  []string
	Source    string
	Applied   bool
	CreatedAt time.Time
	Revision  int
	RevisedAt time.Time
}

// ModuleBrief is a module generation request.
type ModuleBrief struct {
	Description string
	Surfaces    []string
}

// ModulePort is the installed-module surface the module tools need.
type ModulePort interface {
	List(ctx context.Context) ([]ModuleInfo, error)
	Get(ctx context.Context, name string) (ModuleInfo, error)
	Applied(ctx context.Context, name string) (bool, error)
	ValidateBrief(ctx context.Context, brief ModuleBrief) error
	Generate(ctx context.Context, actor assistantdomain.Actor, brief ModuleBrief) (ModuleInfo, error)
	Revise(ctx context.Context, actor assistantdomain.Actor, name string, feedback []string) (ModuleInfo, error)
	RestoreRevision(ctx context.Context, name string, number int) (ModuleInfo, error)
	Delete(ctx context.Context, name string) error
}

// ContentInfo is the content projection the content tools work with.
type ContentInfo struct {
	ID       int
	Title    string
	Slug     string
	Status   string
	PostType string
}

// DraftRequest is a new draft's content.
type DraftRequest struct {
	Title           string
	Content         string
	PostType        string
	MetaDescription string
}

// ContentPort is the content surface the content tools need.
type ContentPort interface {
	Search(ctx context.Context, query string, limit int) ([]ContentInfo, error)
	Get(ctx context.Context, id int) (ContentInfo, error)
	CreateDraft(ctx context.Context, actor assistantdomain.Actor, req DraftRequest) (ContentInfo, error)
	DeleteContent(ctx context.Context, actor assistantdomain.Actor, id int) error
}

// CommentInfo is the comment projection the comment tools work with.
type CommentInfo struct {
	ID        int
	ContentID int
	Author    string
	Text      string
	Status    string
}

// FieldInfo is the custom-field projection the post type tools work
// with. Its JSON shape mirrors the post type API's field schema.
type FieldInfo struct {
	Name      string   `json:"name"`
	Slug      string   `json:"slug"`
	Type      string   `json:"type"`
	Required  bool     `json:"required,omitempty"`
	Options   []string `json:"options,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	MaxLength *int     `json:"maxLength,omitempty"`
	MaxItems  *int     `json:"maxItems,omitempty"`
}

// PostTypeInfo is the post type projection the post type tools work
// with. Its JSON shape mirrors the post type API payload.
type PostTypeInfo struct {
	Name          string      `json:"name"`
	Slug          string      `json:"slug"`
	Description   string      `json:"description,omitempty"`
	NameID        string      `json:"name_id,omitempty"`
	DescriptionID string      `json:"description_id,omitempty"`
	Supports      []string    `json:"supports"`
	Fields        []FieldInfo `json:"fields"`
	SystemFields  []FieldInfo `json:"systemFields"`
	Hidden        bool        `json:"hidden,omitempty"`
	Source        string      `json:"source,omitempty"`
}

// PostTypePort is the runtime post type surface the post type tools
// need. ValidateCreate, ValidateUpdate, and ValidateDelete run the
// domain's refusals without persisting, so a plan never confirms a
// change the apply would refuse.
type PostTypePort interface {
	List(ctx context.Context) ([]PostTypeInfo, error)
	Get(ctx context.Context, slug string) (PostTypeInfo, error)
	CountByPostType(ctx context.Context, slug string) (int, error)
	CountFieldValues(ctx context.Context, slug string) (map[string]int, error)
	ValidateCreate(ctx context.Context, pt PostTypeInfo) error
	ValidateUpdate(ctx context.Context, slug string, pt PostTypeInfo) error
	ValidateDelete(ctx context.Context, slug string) error
	Create(ctx context.Context, pt PostTypeInfo) (PostTypeInfo, error)
	Update(ctx context.Context, slug string, pt PostTypeInfo) (PostTypeInfo, error)
	Delete(ctx context.Context, slug string) error
}

// CommentPort is the comment surface the comment tools need.
type CommentPort interface {
	List(ctx context.Context, status string) ([]CommentInfo, error)
	Get(ctx context.Context, id int) (CommentInfo, error)
	Reply(ctx context.Context, actor assistantdomain.Actor, contentID int, text string) (CommentInfo, error)
	DeleteComment(ctx context.Context, id int) error
	SetStatus(ctx context.Context, id int, status string) error
}
