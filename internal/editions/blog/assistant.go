package blog

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strconv"
	"strings"

	mdconv "github.com/aristorinjuang/lesstruct/internal/content/markdown"
	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	"github.com/aristorinjuang/lesstruct/kernel"
	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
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

// briefStore is the assistant repository slice the site port needs.
type briefStore interface {
	GetSiteBrief(ctx context.Context) (*assistantdomain.SiteBrief, error)
	PutSiteBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error
}

func contentInfo(item *kernelcontent.Content) assistanttools.ContentInfo {
	return assistanttools.ContentInfo{
		ID:       item.ID,
		Title:    item.Title,
		Slug:     item.Slug,
		Status:   string(item.Status),
		PostType: item.PostType,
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

func commentInfo(comment *commentdomain.Comment) assistanttools.CommentInfo {
	return assistanttools.CommentInfo{
		ID:        comment.ID,
		ContentID: comment.ContentID,
		Author:    comment.Author,
		Text:      comment.Comment,
		Status:    string(comment.Status),
	}
}

// assistantSitePort adapts the platform facts to the assistant's site
// tools: the active theme, post types, and edition switches.
type assistantSitePort struct {
	activation      themeActivation
	briefs          briefStore
	postTypes       *posttype.Service
	commentsEnabled bool
	headlessEnabled bool
	primaryLanguage string
}

// Summary returns the fresh site summary JSON for the prompt and the
// site.summary tool. Post types come from the live registry, so a type
// created or deleted at runtime is listed (or missing) at once instead
// of waiting for a restart to refresh the startup slug snapshot.
func (p *assistantSitePort) Summary(ctx context.Context) (json.RawMessage, error) {
	var slugs []string
	if p.postTypes != nil {
		for _, pt := range p.postTypes.GetAll() {
			slugs = append(slugs, pt.Slug)
		}
		slices.Sort(slugs)
	}
	summary := map[string]any{
		"activeTheme":     p.activation.ActiveTheme(ctx),
		"postTypes":       slugs,
		"commentsEnabled": p.commentsEnabled,
		"headlessEnabled": p.headlessEnabled,
		"primaryLanguage": p.primaryLanguage,
	}
	raw, err := json.Marshal(summary)
	if err != nil {
		return nil, fmt.Errorf("failed to encode site summary: %w", err)
	}
	return raw, nil
}

// GetBrief is unused here: the site brief lives in the assistant store,
// which the siteUpdateBrief tool reaches through the repository-backed
// port below.
func (p *assistantSitePort) GetBrief(ctx context.Context) (*assistantdomain.SiteBrief, error) {
	return p.briefs.GetSiteBrief(ctx)
}

// PutBrief stores the site brief through the assistant repository.
func (p *assistantSitePort) PutBrief(ctx context.Context, brief assistantdomain.SiteBrief, updatedBy int) error {
	return p.briefs.PutSiteBrief(ctx, brief, updatedBy)
}

// NewAssistantSitePort builds the site port over the activation reader,
// the assistant repository, and the edition facts.
func NewAssistantSitePort(
	activation themeActivation,
	briefs briefStore,
	postTypes *posttype.Service,
	commentsEnabled bool,
	headlessEnabled bool,
	primaryLanguage string,
) *assistantSitePort {
	return &assistantSitePort{
		activation:      activation,
		briefs:          briefs,
		postTypes:       postTypes,
		commentsEnabled: commentsEnabled,
		headlessEnabled: headlessEnabled,
		primaryLanguage: primaryLanguage,
	}
}

// assistantThemePort adapts the theme generator service and the
// config-backed activation store to the assistant's theme tools.
type assistantThemePort struct {
	service    *themegendomain.Service
	activation themeActivation
	edition    themegendomain.Edition
	reloader   func(ctx context.Context) error
}

// List returns the installed-theme projections.
func (p *assistantThemePort) List(ctx context.Context) ([]assistanttools.ThemeInfo, error) {
	themes, err := p.service.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]assistanttools.ThemeInfo, 0, len(themes))
	for _, theme := range themes {
		out = append(out, assistanttools.ThemeInfo{
			Name:      theme.Name,
			Edition:   string(theme.Edition),
			Source:    theme.Source,
			Active:    theme.Active,
			CreatedAt: theme.CreatedAt,
			Revision:  theme.Revision,
			RevisedAt: theme.RevisedAt,
		})
	}
	return out, nil
}

// Get returns one installed theme by name.
func (p *assistantThemePort) Get(ctx context.Context, name string) (assistanttools.ThemeInfo, error) {
	theme, err := p.service.Get(ctx, name)
	if err != nil {
		return assistanttools.ThemeInfo{}, err
	}
	return assistanttools.ThemeInfo{
		Name:      theme.Name,
		Edition:   string(theme.Edition),
		Revision:  theme.Revision,
		RevisedAt: theme.RevisedAt,
	}, nil
}

// Active returns the currently active theme name ("" when embedded).
func (p *assistantThemePort) Active(ctx context.Context) (string, error) {
	return p.activation.ActiveTheme(ctx), nil
}

// Generate generates and installs a theme through the theme generator
// service (validation gate and repair loop included).
func (p *assistantThemePort) Generate(
	ctx context.Context,
	_ assistantdomain.Actor,
	brief assistanttools.ThemeBrief,
) (assistanttools.ThemeInfo, error) {
	description := strings.TrimSpace(brief.Description)
	genBrief := themegendomain.NewBrief(description, brief.Style, false)
	// Carry the confirmed name structurally: the themegen service installs
	// under it regardless of the slug its model picks, so the prose hint is
	// no longer the only thing pinning the name.
	genBrief.Name = brief.Name
	theme, _, err := p.service.Generate(ctx, genBrief, p.edition)
	if err != nil {
		return assistanttools.ThemeInfo{}, err
	}
	return assistanttools.ThemeInfo{
		Name:    theme.Name,
		Edition: string(theme.Edition),
	}, nil
}

// Revise installs a new revision of a theme through the theme generator
// service (validation gate and repair loop included).
func (p *assistantThemePort) Revise(
	ctx context.Context,
	_ assistantdomain.Actor,
	name string,
	feedback []string,
) (assistanttools.ThemeInfo, error) {
	theme, _, revision, err := p.service.Revise(ctx, name, feedback, p.edition)
	if err != nil {
		if errors.Is(err, themegendomain.ErrThemeActive) {
			return assistanttools.ThemeInfo{}, assistantdomain.ErrThemeActive
		}
		return assistanttools.ThemeInfo{}, reviseAdapterError(err, themegendomain.ErrGenerationUnavailable, themegendomain.ErrReviseTooLarge, themegendomain.ErrThemeNotGenerated, "only generated themes can be revised")
	}
	return assistanttools.ThemeInfo{
		Name:      theme.Name,
		Edition:   string(theme.Edition),
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// RestoreRevision brings a kept theme revision back as a new revision.
func (p *assistantThemePort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.ThemeInfo, error) {
	revision, err := p.service.RestoreRevision(ctx, name, number)
	if err != nil {
		return assistanttools.ThemeInfo{}, restoreAdapterError(err, themegendomain.ErrThemeNotFound, themegendomain.ErrRevisionNotFound)
	}
	return assistanttools.ThemeInfo{
		Name:      name,
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// Activate makes a theme live and hot-applies it; a failed reload
// restores the previous activation so the switch stays transactional.
// It runs the same validation gate as the theme generator's activation
// endpoint before saving anything.
func (p *assistantThemePort) Activate(ctx context.Context, name string) error {
	theme, err := p.service.Get(ctx, name)
	if err != nil {
		return err
	}
	if report := p.service.Validate(ctx, theme); !report.Valid {
		return fmt.Errorf("theme %s failed validation", name)
	}
	previous := p.activation.ActiveTheme(ctx)
	if err := p.activation.SaveActive(ctx, name); err != nil {
		return err
	}
	if p.reloader == nil {
		return nil
	}
	if err := p.reloader(ctx); err != nil {
		if previous == "" {
			_ = p.activation.ClearActive(ctx)
		} else {
			_ = p.activation.SaveActive(ctx, previous)
		}
		return fmt.Errorf("theme activation reload failed: %w", err)
	}
	return nil
}

// Deactivate clears the active theme and reloads; a failed reload
// restores the previous activation, mirroring Activate.
func (p *assistantThemePort) Deactivate(ctx context.Context) error {
	previous := p.activation.ActiveTheme(ctx)
	if err := p.activation.ClearActive(ctx); err != nil {
		return err
	}
	if p.reloader != nil {
		if err := p.reloader(ctx); err != nil {
			if previous != "" {
				_ = p.activation.SaveActive(ctx, previous)
			}
			return fmt.Errorf("theme deactivation reload failed: %w", err)
		}
	}
	return nil
}

// Delete removes an installed theme.
func (p *assistantThemePort) Delete(ctx context.Context, name string) error {
	return p.service.Delete(ctx, name)
}

// NewAssistantThemePort builds the theme port over the generator service,
// the activation store, and the edition reloader.
func NewAssistantThemePort(
	service *themegendomain.Service,
	activation themeActivation,
	edition themegendomain.Edition,
	reloader func(ctx context.Context) error,
) *assistantThemePort {
	return &assistantThemePort{
		service:    service,
		activation: activation,
		edition:    edition,
		reloader:   reloader,
	}
}

// assistantPluginPort adapts the plugin generator service to the
// assistant's plugin tools. Generated projects stay inert source: the
// assistant never builds or installs a plugin.
type assistantPluginPort struct {
	service *plugingendomain.Service
}

// List returns the installed-plugin projections.
func (p *assistantPluginPort) List(ctx context.Context) ([]assistanttools.PluginInfo, error) {
	projects, err := p.service.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]assistanttools.PluginInfo, 0, len(projects))
	for _, project := range projects {
		out = append(out, assistanttools.PluginInfo{
			Name:      project.Name,
			Language:  project.Language,
			Hooks:     project.Hooks,
			Source:    project.Source,
			CreatedAt: project.CreatedAt,
			Revision:  project.Revision,
			RevisedAt: project.RevisedAt,
		})
	}
	return out, nil
}

// Get returns one installed plugin by name.
func (p *assistantPluginPort) Get(ctx context.Context, name string) (assistanttools.PluginInfo, error) {
	project, err := p.service.Get(ctx, name)
	if err != nil {
		return assistanttools.PluginInfo{}, err
	}
	return assistanttools.PluginInfo{
		Name:      project.Name,
		Language:  project.Language,
		Hooks:     project.Hooks,
		Revision:  project.Revision,
		RevisedAt: project.RevisedAt,
	}, nil
}

// Built reports whether a built .wasm artifact for the plugin exists in
// the host's plugins directory.
func (p *assistantPluginPort) Built(ctx context.Context, name string) (bool, error) {
	return p.service.Built(ctx, name)
}

// ValidateBrief checks a plugin generation brief against the plugin
// generator's brief contract (known hooks and capabilities).
func (p *assistantPluginPort) ValidateBrief(_ context.Context, brief assistanttools.PluginBrief) error {
	language := strings.TrimSpace(brief.Language)
	if language == "" {
		language = "go"
	}
	return plugingendomain.ValidateBrief(plugingendomain.NewBrief(
		strings.TrimSpace(brief.Description),
		language,
		brief.Hooks,
		brief.Capabilities,
	))
}

// Generate generates and installs a plugin source project through the
// plugin generator service (validation gate and repair loop included).
func (p *assistantPluginPort) Generate(
	ctx context.Context,
	_ assistantdomain.Actor,
	brief assistanttools.PluginBrief,
) (assistanttools.PluginInfo, error) {
	language := strings.TrimSpace(brief.Language)
	if language == "" {
		language = "go"
	}
	project, _, err := p.service.Generate(ctx, plugingendomain.NewBrief(
		strings.TrimSpace(brief.Description),
		language,
		brief.Hooks,
		brief.Capabilities,
	))
	if err != nil {
		return assistanttools.PluginInfo{}, err
	}
	revision := max(1, project.Revision)
	return assistanttools.PluginInfo{
		Name:     project.Name,
		Language: project.Language,
		Hooks:    project.Hooks,
		Revision: revision,
	}, nil
}

// Revise installs a new revision of a plugin project.
func (p *assistantPluginPort) Revise(
	ctx context.Context,
	_ assistantdomain.Actor,
	name string,
	feedback []string,
) (assistanttools.PluginInfo, error) {
	project, _, revision, err := p.service.Revise(ctx, name, feedback)
	if err != nil {
		if errors.Is(err, plugingendomain.ErrProjectNotGenerated) {
			return assistanttools.PluginInfo{}, &assistantdomain.ValidationError{Message: "only generated plugins can be revised"}
		}
		return assistanttools.PluginInfo{}, reviseAdapterError(err, plugingendomain.ErrGenerationUnavailable, plugingendomain.ErrReviseTooLarge, plugingendomain.ErrReviseGrantsChanged, "a revision keeps hooks and capabilities; generate a new plugin instead")
	}
	return assistanttools.PluginInfo{
		Name:      project.Name,
		Language:  project.Language,
		Hooks:     project.Hooks,
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// RestoreRevision brings a kept plugin revision back as a new revision.
func (p *assistantPluginPort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.PluginInfo, error) {
	revision, err := p.service.RestoreRevision(ctx, name, number)
	if err != nil {
		return assistanttools.PluginInfo{}, restoreAdapterError(err, plugingendomain.ErrProjectNotFound, plugingendomain.ErrRevisionNotFound)
	}
	return assistanttools.PluginInfo{
		Name:      name,
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// Delete removes an installed plugin project.
func (p *assistantPluginPort) Delete(ctx context.Context, name string) error {
	return p.service.Delete(ctx, name)
}

// NewAssistantPluginPort builds the plugin port over the generator service.
func NewAssistantPluginPort(service *plugingendomain.Service) *assistantPluginPort {
	return &assistantPluginPort{service: service}
}

// assistantModulePort adapts the module generator service to the
// assistant's module tools. Generated projects stay inert source: the
// assistant never applies a module to the checkout.
type assistantModulePort struct {
	service *modgendomain.Service
}

// List returns the installed-module projections.
func (p *assistantModulePort) List(ctx context.Context) ([]assistanttools.ModuleInfo, error) {
	projects, err := p.service.List(ctx)
	if err != nil {
		return nil, err
	}
	out := make([]assistanttools.ModuleInfo, 0, len(projects))
	for _, project := range projects {
		out = append(out, assistanttools.ModuleInfo{
			Name:      project.Name,
			Surfaces:  project.Surfaces,
			Source:    project.Source,
			Applied:   project.Applied,
			CreatedAt: project.CreatedAt,
			Revision:  project.Revision,
			RevisedAt: project.RevisedAt,
		})
	}
	return out, nil
}

// Get returns one installed module by name.
func (p *assistantModulePort) Get(ctx context.Context, name string) (assistanttools.ModuleInfo, error) {
	project, err := p.service.Get(ctx, name)
	if err != nil {
		return assistanttools.ModuleInfo{}, err
	}
	return assistanttools.ModuleInfo{
		Name:      project.Name,
		Surfaces:  project.Surfaces,
		Revision:  project.Revision,
		RevisedAt: project.RevisedAt,
	}, nil
}

// Applied reports whether the module is applied in the source checkout.
// An absent project reads as not applied, not an error: the caller's
// next step (RestoreRevision, Delete) surfaces the mapped not-found
// error itself, mirroring the plugin port's Built check.
func (p *assistantModulePort) Applied(ctx context.Context, name string) (bool, error) {
	projects, err := p.service.List(ctx)
	if err != nil {
		return false, err
	}
	for _, project := range projects {
		if project.Name == name {
			return project.Applied, nil
		}
	}
	return false, nil
}

// ValidateBrief checks a module generation brief against the module
// generator's brief contract (known surfaces).
func (p *assistantModulePort) ValidateBrief(_ context.Context, brief assistanttools.ModuleBrief) error {
	return modgendomain.ValidateBrief(modgendomain.NewBrief(
		strings.TrimSpace(brief.Description),
		brief.Surfaces,
	))
}

// Generate generates and installs a module source project through the
// module generator service (validation gate and repair loop included).
func (p *assistantModulePort) Generate(
	ctx context.Context,
	_ assistantdomain.Actor,
	brief assistanttools.ModuleBrief,
) (assistanttools.ModuleInfo, error) {
	project, _, err := p.service.Generate(ctx, modgendomain.NewBrief(
		strings.TrimSpace(brief.Description),
		brief.Surfaces,
	))
	if err != nil {
		return assistanttools.ModuleInfo{}, err
	}
	revision := max(1, project.Revision)
	return assistanttools.ModuleInfo{
		Name:     project.Name,
		Surfaces: project.Surfaces,
		Revision: revision,
	}, nil
}

// Revise installs a new revision of a module project.
func (p *assistantModulePort) Revise(
	ctx context.Context,
	_ assistantdomain.Actor,
	name string,
	feedback []string,
) (assistanttools.ModuleInfo, error) {
	project, _, revision, err := p.service.Revise(ctx, name, feedback)
	if err != nil {
		if errors.Is(err, modgendomain.ErrProjectNotGenerated) {
			return assistanttools.ModuleInfo{}, &assistantdomain.ValidationError{Message: "only generated modules can be revised"}
		}
		return assistanttools.ModuleInfo{}, reviseAdapterError(err, modgendomain.ErrGenerationUnavailable, modgendomain.ErrReviseTooLarge, modgendomain.ErrReviseSurfacesChanged, "a revision keeps its declared surfaces; generate a new module instead")
	}
	return assistanttools.ModuleInfo{
		Name:      project.Name,
		Surfaces:  project.Surfaces,
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// RestoreRevision brings a kept module revision back as a new revision.
func (p *assistantModulePort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.ModuleInfo, error) {
	revision, err := p.service.RestoreRevision(ctx, name, number)
	if err != nil {
		return assistanttools.ModuleInfo{}, restoreAdapterError(err, modgendomain.ErrProjectNotFound, modgendomain.ErrRevisionNotFound)
	}
	return assistanttools.ModuleInfo{
		Name:      name,
		Revision:  revision.Number,
		RevisedAt: revision.RevisedAt,
	}, nil
}

// Delete removes an installed module project.
func (p *assistantModulePort) Delete(ctx context.Context, name string) error {
	_, err := p.service.Delete(ctx, name)
	return err
}

// NewAssistantModulePort builds the module port over the generator service.
func NewAssistantModulePort(service *modgendomain.Service) *assistantModulePort {
	return &assistantModulePort{service: service}
}

// assistantContentPort adapts the content service to the assistant's
// content tools.
type assistantContentPort struct {
	service *contentservice.Service
}

// Search searches content visible to the assistant.
func (p *assistantContentPort) Search(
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
func (p *assistantContentPort) Get(ctx context.Context, id int) (assistanttools.ContentInfo, error) {
	item, err := p.service.GetByID(ctx, id)
	if err != nil {
		return assistanttools.ContentInfo{}, err
	}
	return contentInfo(item), nil
}

// CreateDraft creates an unpublished draft as the acting admin. Model
// text is always Markdown: a stray "<" must not relabel it as raw HTML.
// Like the content handlers, the Markdown is converted to TipTap JSON on
// write and stored with the markdown format.
func (p *assistantContentPort) CreateDraft(
	ctx context.Context,
	actor assistantdomain.Actor,
	req assistanttools.DraftRequest,
) (assistanttools.ContentInfo, error) {
	converted, err := mdconv.Convert(req.Content)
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
func (p *assistantContentPort) DeleteContent(ctx context.Context, actor assistantdomain.Actor, id int) error {
	return p.service.DeleteContent(ctx, id, assistantPrincipal(actor))
}

// NewAssistantContentPort builds the content port over the content service.
func NewAssistantContentPort(service *contentservice.Service) *assistantContentPort {
	return &assistantContentPort{service: service}
}

// assistantCommentPort adapts the comment service to the assistant's
// comment tools.
type assistantCommentPort struct {
	service *commentdomain.Service
}

// List returns comments in one moderation status (pending by default).
func (p *assistantCommentPort) List(ctx context.Context, status string) ([]assistanttools.CommentInfo, error) {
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
func (p *assistantCommentPort) Get(ctx context.Context, id int) (assistanttools.CommentInfo, error) {
	comment, err := p.service.GetComment(ctx, id)
	if err != nil {
		return assistanttools.CommentInfo{}, err
	}
	return commentInfo(comment), nil
}

// Reply posts the owner's reply and approves it so it is public.
func (p *assistantCommentPort) Reply(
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
func (p *assistantCommentPort) DeleteComment(ctx context.Context, id int) error {
	return p.service.DeleteComment(ctx, id)
}

// SetStatus moves one comment to a moderation status.
func (p *assistantCommentPort) SetStatus(ctx context.Context, id int, status string) error {
	return p.service.UpdateCommentStatus(ctx, id, commentdomain.CommentStatus(status))
}

// NewAssistantCommentPort builds the comment port over the comment service.
func NewAssistantCommentPort(service *commentdomain.Service) *assistantCommentPort {
	return &assistantCommentPort{service: service}
}

// assistantPostTypePort adapts the posttypes registry service to the
// assistant's post type tools. Refusals keep their reason (see
// postTypeAdapterError); content counts come from the edition's
// content counter.
type assistantPostTypePort struct {
	service *posttype.Service
	counter *postTypeContentCounter
}

// List returns every registered post type by slug.
func (p *assistantPostTypePort) List(ctx context.Context) ([]assistanttools.PostTypeInfo, error) {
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
func (p *assistantPostTypePort) Get(ctx context.Context, slug string) (assistanttools.PostTypeInfo, error) {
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
func (p *assistantPostTypePort) CountByPostType(ctx context.Context, slug string) (int, error) {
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
func (p *assistantPostTypePort) CountFieldValues(ctx context.Context, slug string) (map[string]int, error) {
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
func (p *assistantPostTypePort) ValidateCreate(ctx context.Context, info assistanttools.PostTypeInfo) error {
	if err := p.service.ValidateCreate(postTypeOf(info)); err != nil {
		return postTypeAdapterError(err, info.Slug)
	}
	return nil
}

// ValidateUpdate runs the domain's update refusals without persisting.
func (p *assistantPostTypePort) ValidateUpdate(ctx context.Context, slug string, info assistanttools.PostTypeInfo) error {
	if err := p.service.ValidateUpdate(slug, postTypeOf(info)); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// ValidateDelete runs the domain's delete refusals (content still
// present, configuration still naming the slug) without deleting.
func (p *assistantPostTypePort) ValidateDelete(ctx context.Context, slug string) error {
	if err := p.service.ValidateDelete(slug); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// Create persists and registers one runtime post type.
func (p *assistantPostTypePort) Create(ctx context.Context, info assistanttools.PostTypeInfo) (assistanttools.PostTypeInfo, error) {
	created, err := p.service.Create(postTypeOf(info))
	if err != nil {
		return assistanttools.PostTypeInfo{}, postTypeAdapterError(err, info.Slug)
	}
	return postTypeInfoOf(created), nil
}

// Update replaces one runtime post type's definition.
func (p *assistantPostTypePort) Update(ctx context.Context, slug string, info assistanttools.PostTypeInfo) (assistanttools.PostTypeInfo, error) {
	updated, err := p.service.Update(slug, postTypeOf(info))
	if err != nil {
		return assistanttools.PostTypeInfo{}, postTypeAdapterError(err, slug)
	}
	return postTypeInfoOf(updated), nil
}

// Delete removes one runtime post type.
func (p *assistantPostTypePort) Delete(ctx context.Context, slug string) error {
	if err := p.service.Delete(slug); err != nil {
		return postTypeAdapterError(err, slug)
	}
	return nil
}

// NewAssistantPostTypePort builds the post type port over the registry
// service and the edition's content counter.
func NewAssistantPostTypePort(service *posttype.Service, counter *postTypeContentCounter) *assistantPostTypePort {
	return &assistantPostTypePort{
		service: service,
		counter: counter,
	}
}

// assistantJobs adapts the kernel job runner to the assistant API's
// JobEnqueuer seam.
type assistantJobs struct {
	runner      *jobs.Runner
	service     *assistantdomain.Service
	turnBudget  int
	applyBudget int
}

// EnqueueTurn starts one assistant_turn job running the turn.
func (j *assistantJobs) EnqueueTurn(
	ctx context.Context,
	actor assistantdomain.Actor,
	conversationID int64,
	messageID int64,
) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_turn", BudgetSeconds: j.turnBudget}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		if err := j.service.RunTurn(jobCtx, actor, conversationID, messageID); err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "turn_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		return "", err
	}
	return job.ID, nil
}

// EnqueueApply starts one assistant_apply job running a confirmed
// proposal.
func (j *assistantJobs) EnqueueApply(
	ctx context.Context,
	actor assistantdomain.Actor,
	proposalID int64,
) (string, error) {
	job, err := j.runner.Enqueue(ctx, jobs.Job{Kind: "assistant_apply", BudgetSeconds: j.applyBudget}, func(jobCtx context.Context) (json.RawMessage, *jobs.JobError) {
		if _, err := j.service.RunProposal(jobCtx, actor, proposalID); err != nil {
			return nil, &jobs.JobError{Status: http.StatusInternalServerError, Code: "apply_failed", Message: err.Error()}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	if err != nil {
		return "", err
	}
	// The job ID is deliberately not written back onto the proposal: the
	// apply job can finish before the write lands, and a read-modify-write
	// snapshot would revert the applied proposal (and wipe its result).
	return job.ID, nil
}

// NewAssistantJobs builds the job adapter over a runner and the service.
func NewAssistantJobs(
	runner *jobs.Runner,
	service *assistantdomain.Service,
	turnBudget int,
	applyBudget int,
) *assistantJobs {
	return &assistantJobs{
		runner:      runner,
		service:     service,
		turnBudget:  turnBudget,
		applyBudget: applyBudget,
	}
}
