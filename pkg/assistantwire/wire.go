// Package assistantwire composes the Lesstruct Assistant's tool catalog
// for hosts that embed Lesstruct as a library. The adapters that give the
// assistant its hands — site, theme, content, comment, plugin, module and
// post type ports — live here instead of in an edition's internal tree, so
// a host outside this module can wire the assistant from this package
// alone. Core-internal collaborators (the content service, the markdown
// converter, the edition's post type counter) enter as the small
// interfaces declared below; the blog edition passes what it passes today
// and a host passes its own implementations.
package assistantwire

import (
	"context"
	"errors"
	"strconv"

	"github.com/aristorinjuang/lesstruct/kernel"
	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	commentdomain "github.com/aristorinjuang/lesstruct/modules/comments/domain"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
)

func assistantPrincipal(actor assistantdomain.Actor) kernel.Principal {
	role := actor.Role
	if role == "" {
		role = kernelcontent.RoleAdmin
	}
	return kernel.Principal{
		ID:       strconv.Itoa(actor.UserID),
		Username: actor.Username,
		Roles:    []string{role},
	}
}

// reviseAdapterError maps one generator's revise sentinels onto the
// assistant errors the tools understand: a missing model key becomes
// ErrModelUnavailable (the tool answers with its model-unavailable
// note), and an oversized revision becomes a validation error carrying
// the owner-safe reason. A revision a generator refused for changing
// something a revision must keep, or for revising an artifact it did
// not generate (changed, with changedMessage), becomes the validation
// error carrying that message. Every other error passes through
// unchanged.
func reviseAdapterError(err error, unavailable, tooLarge, changed error, changedMessage string) error {
	switch {
	case errors.Is(err, unavailable):
		return assistantdomain.ErrModelUnavailable
	case errors.Is(err, changed):
		return &assistantdomain.ValidationError{Message: changedMessage}
	case errors.Is(err, tooLarge):
		return &assistantdomain.ValidationError{Message: "previous files are too large to revise"}
	default:
		return err
	}
}

// restoreAdapterError maps a generator's missing-artifact and
// missing-revision sentinels onto the validation error the undo card
// shows verbatim: an undo whose snapshot was pruned, or whose artifact
// was deleted, is a fixable stale state, not a 500. Every other error —
// a live theme refusing the restore, say — passes through unchanged.
func restoreAdapterError(err error, notFound, revisionNotFound error) error {
	switch {
	case errors.Is(err, notFound), errors.Is(err, revisionNotFound):
		return &assistantdomain.ValidationError{Message: "that revision is no longer kept"}
	default:
		return err
	}
}

// ThemeActivation is the active-theme store seam the site and theme
// ports read and write: which installed theme is live, and the switch
// to another one (or back to the embedded default).
type ThemeActivation interface {
	ActiveTheme(ctx context.Context) string
	SaveActive(ctx context.Context, name string) error
	ClearActive(ctx context.Context) error
}

// BriefStore is the assistant repository slice the site port needs.
type BriefStore interface {
	GetSiteBrief(ctx context.Context) (*assistantdomain.SiteBrief, error)
	PutSiteBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error
}

// ContentService is the content-store seam the content port sits over:
// the four operations the assistant's draft and search tools need,
// expressed in kernel content types so a host's own content service can
// satisfy it without Core's internal one.
type ContentService interface {
	ListByCursor(ctx context.Context, userID int, limit int, beforeID int, filters kernelcontent.ContentFilters) ([]*kernelcontent.Content, error)
	GetByID(ctx context.Context, id int) (*kernelcontent.Content, error)
	Create(ctx context.Context, principal kernel.Principal, req kernelcontent.CreateContentRequest) (*kernelcontent.Content, error)
	DeleteContent(ctx context.Context, id int, principal kernel.Principal) error
}

// PostTypeContentCounter is the content-count seam the post type port
// needs: how many items carry a post type, in total and per custom
// field value. It carries no context — the host's counter bounds each
// scan with a deadline of its own.
type PostTypeContentCounter interface {
	CountByPostType(slug string) (int, error)
	CountFieldValues(slug string) (map[string]int, error)
}

// MarkdownConverter converts model-written Markdown into the stored
// body a draft is saved with. A nil converter leaves the content
// port's reads working but refuses draft creation (see
// AssistantContentPort.CreateDraft).
type MarkdownConverter func(markdown string) (string, error)

// Deps carries every dependency NewCatalog needs to build the assistant
// tool catalog. A nil dependency leaves its tool group unregistered:
// the catalog a host builds is exactly as wide as the services it
// passes.
type Deps struct {
	// Activation and Briefs back the site port (the active theme, the
	// site summary, the stored site brief).
	Activation ThemeActivation
	Briefs     BriefStore
	// PostTypes and PostTypeCounter back the post type tools. The
	// counter may stay nil (the module disabled on the host); the port
	// then refuses counts with an explanation instead of failing.
	PostTypes       *posttype.Service
	PostTypeCounter PostTypeContentCounter
	// CommentsEnabled, HeadlessEnabled and PrimaryLanguage are the
	// edition facts the site summary reports.
	CommentsEnabled   bool
	HeadlessEnabled   bool
	PrimaryLanguage   string
	ThemeService      *themegendomain.Service
	ThemeEdition      themegendomain.Edition
	ThemeReloader     func(ctx context.Context) error
	Content           ContentService
	MarkdownConverter MarkdownConverter
	CommentService    *commentdomain.Service
	PluginService     *plugingendomain.Service
	ModuleService     *modgendomain.Service
}

// NewCatalog builds the assistant tool catalog over Deps in one call.
func NewCatalog(deps Deps) *assistanttools.Registry {
	toolDeps := assistanttools.Deps{}
	if deps.Activation != nil && deps.Briefs != nil {
		toolDeps.Site = NewAssistantSitePort(
			deps.Activation,
			deps.Briefs,
			deps.PostTypes,
			deps.CommentsEnabled,
			deps.HeadlessEnabled,
			deps.PrimaryLanguage,
		)
	}
	if deps.ThemeService != nil && deps.Activation != nil {
		toolDeps.Themes = NewAssistantThemePort(
			deps.ThemeService,
			deps.Activation,
			deps.ThemeEdition,
			deps.ThemeReloader,
		)
	}
	if deps.Content != nil {
		toolDeps.Content = NewAssistantContentPort(deps.Content, deps.MarkdownConverter)
	}
	if deps.CommentService != nil {
		toolDeps.Comments = NewAssistantCommentPort(deps.CommentService)
	}
	if deps.PluginService != nil {
		toolDeps.Plugins = NewAssistantPluginPort(deps.PluginService)
	}
	if deps.ModuleService != nil {
		toolDeps.Modules = NewAssistantModulePort(deps.ModuleService)
	}
	if deps.PostTypes != nil {
		toolDeps.PostTypes = NewAssistantPostTypePort(deps.PostTypes, deps.PostTypeCounter)
	}
	return assistanttools.NewCatalog(toolDeps)
}
