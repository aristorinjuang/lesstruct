package tools

import (
	"context"
	"encoding/json"
	"fmt"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

// Deps carries the narrow ports the catalog's tools sit over. A nil port
// leaves that group unregistered.
type Deps struct {
	Site      SitePort
	Themes    ThemePort
	Content   ContentPort
	Comments  CommentPort
	Plugins   PluginPort
	Modules   ModulePort
	PostTypes PostTypePort
}

var _ assistantdomain.Catalog = (*Registry)(nil)

// Registry is the tool catalog: every registered read and change tool.
// It implements the domain Catalog port the service and the agent use.
type Registry struct {
	reads   map[string]ReadTool
	changes map[string]ChangeTool
	ordered []assistantdomain.ToolDescriptor
}

func (r *Registry) addRead(tool ReadTool) {
	r.reads[tool.Descriptor().Name] = tool
	r.ordered = append(r.ordered, tool.Descriptor())
}

func (r *Registry) addChange(tool ChangeTool) {
	r.changes[tool.Descriptor().Name] = tool
	r.ordered = append(r.ordered, tool.Descriptor())
}

func (r *Registry) changeTool(name string) (ChangeTool, error) {
	tool, ok := r.changes[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", assistantdomain.ErrToolNotFound, name)
	}
	return tool, nil
}

// Descriptors returns every tool in registration order.
func (r *Registry) Descriptors() []assistantdomain.ToolDescriptor {
	out := make([]assistantdomain.ToolDescriptor, len(r.ordered))
	copy(out, r.ordered)
	return out
}

// Descriptor returns one tool's descriptor.
func (r *Registry) Descriptor(name string) (assistantdomain.ToolDescriptor, bool) {
	for _, descriptor := range r.ordered {
		if descriptor.Name == name {
			return descriptor, true
		}
	}
	return assistantdomain.ToolDescriptor{}, false
}

// RunRead runs one read tool.
func (r *Registry) RunRead(ctx context.Context, actor assistantdomain.Actor, name string, args json.RawMessage) (json.RawMessage, error) {
	tool, ok := r.reads[name]
	if !ok {
		return nil, fmt.Errorf("%w: %s", assistantdomain.ErrToolNotFound, name)
	}
	return tool.Run(ctx, actor, args)
}

// PlanChange builds a proposal payload for one change tool.
func (r *Registry) PlanChange(ctx context.Context, actor assistantdomain.Actor, name string, args json.RawMessage) (assistantdomain.PlannedChange, error) {
	tool, err := r.changeTool(name)
	if err != nil {
		return assistantdomain.PlannedChange{}, err
	}
	plan, err := tool.Plan(ctx, actor, args)
	if err != nil {
		return assistantdomain.PlannedChange{}, err
	}
	plan.Kind = name
	return plan, nil
}

// CurrentFingerprint recomputes a proposal's fingerprint against present
// state.
func (r *Registry) CurrentFingerprint(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (string, error) {
	tool, err := r.changeTool(proposal.Kind)
	if err != nil {
		return "", err
	}
	return tool.Fingerprint(ctx, actor, proposal.Arguments, proposal.Undo)
}

// ApplyChange runs one confirmed proposal through its change tool.
func (r *Registry) ApplyChange(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
	tool, err := r.changeTool(proposal.Kind)
	if err != nil {
		return assistantdomain.ApplyOutcome{}, err
	}
	return tool.Apply(ctx, actor, proposal)
}

// UndoChange reverses one applied proposal. A followup proposal written by
// an activation undoes through the activate tool; an undo record written
// by a revision undo carries the displaced revision as its undo payload
// and undoes through that revision's revise tool.
func (r *Registry) UndoChange(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (assistantdomain.ApplyOutcome, error) {
	if proposal.Kind == assistantdomain.ProposalFollowup {
		tool, err := r.changeTool(assistantdomain.ToolThemeActivate)
		if err != nil {
			return assistantdomain.ApplyOutcome{}, err
		}
		name, _ := resultField(proposal.Result, "theme")
		undoProposal := proposal
		undoProposal.Kind = assistantdomain.ToolThemeActivate
		undoProposal.Arguments = marshalChanges(map[string]any{"name": name})
		return tool.Undo(ctx, actor, undoProposal)
	}
	if proposal.Kind == assistantdomain.ProposalUndo {
		for _, routed := range []struct {
			field string
			tool  string
		}{
			{"theme", assistantdomain.ToolThemeRevise},
			{"plugin", assistantdomain.ToolPluginRevise},
			{"module", assistantdomain.ToolModuleRevise},
		} {
			if _, ok := resultField(proposal.Undo, routed.field); !ok {
				continue
			}
			revision, ok := resultInt(proposal.Undo, "revision")
			if !ok || revision < 1 {
				continue
			}
			tool, err := r.changeTool(routed.tool)
			if err != nil {
				return assistantdomain.ApplyOutcome{}, err
			}
			undoProposal := proposal
			undoProposal.Kind = routed.tool
			return tool.Undo(ctx, actor, undoProposal)
		}
		return assistantdomain.ApplyOutcome{}, assistantdomain.ErrInvalidRequest
	}
	tool, err := r.changeTool(proposal.Kind)
	if err != nil {
		return assistantdomain.ApplyOutcome{}, err
	}
	return tool.Undo(ctx, actor, proposal)
}

// ApplyFollowUp runs a one-click follow-up. The only follow-up needing a
// new tool call is activating a freshly generated theme; undo and retry
// are handled by the service directly.
func (r *Registry) ApplyFollowUp(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal, action string) (assistantdomain.ApplyOutcome, error) {
	if action != assistantdomain.FollowUpActivate || (proposal.Kind != assistantdomain.ToolThemeGenerate && proposal.Kind != assistantdomain.ToolThemeRevise) {
		return assistantdomain.ApplyOutcome{}, assistantdomain.ErrInvalidRequest
	}
	name, _ := resultField(proposal.Result, "theme")
	if name == "" {
		name, _ = resultField(proposal.Arguments, "name")
	}
	if name == "" {
		return assistantdomain.ApplyOutcome{}, invalidf("theme name is missing")
	}
	tool, err := r.changeTool(assistantdomain.ToolThemeActivate)
	if err != nil {
		return assistantdomain.ApplyOutcome{}, err
	}
	args := marshalChanges(map[string]any{"name": name})
	plan, err := tool.Plan(ctx, actor, args)
	if err != nil {
		return assistantdomain.ApplyOutcome{}, err
	}
	activateProposal := assistantdomain.Proposal{
		ConversationID: proposal.ConversationID,
		MessageID:      proposal.MessageID,
		Kind:           assistantdomain.ToolThemeActivate,
		Arguments:      args,
		Undo:           plan.Undo,
	}
	return tool.Apply(ctx, actor, activateProposal)
}

// NewCatalog builds the registry over the supplied ports.
func NewCatalog(deps Deps) *Registry {
	registry := &Registry{
		reads:   map[string]ReadTool{},
		changes: map[string]ChangeTool{},
	}
	if deps.Site != nil {
		registry.addRead(&siteSummaryTool{port: deps.Site})
		registry.addRead(&siteGetBriefTool{port: deps.Site})
		registry.addChange(&siteUpdateBriefTool{port: deps.Site})
	}
	if deps.Themes != nil {
		registry.addRead(&themeListTool{port: deps.Themes})
		registry.addRead(&themeGetTool{port: deps.Themes})
		registry.addChange(&themeGenerateTool{port: deps.Themes})
		registry.addChange(&themeReviseTool{port: deps.Themes})
		registry.addChange(&themeActivateTool{port: deps.Themes})
	}
	if deps.Plugins != nil {
		registry.addRead(&pluginListTool{port: deps.Plugins})
		registry.addRead(&pluginGetTool{port: deps.Plugins})
		registry.addChange(&pluginGenerateTool{port: deps.Plugins})
		registry.addChange(&pluginReviseTool{port: deps.Plugins})
	}
	if deps.Modules != nil {
		registry.addRead(&moduleListTool{port: deps.Modules})
		registry.addRead(&moduleGetTool{port: deps.Modules})
		registry.addChange(&moduleGenerateTool{port: deps.Modules})
		registry.addChange(&moduleReviseTool{port: deps.Modules})
	}
	if deps.Content != nil {
		registry.addRead(&contentSearchTool{port: deps.Content})
		registry.addRead(&contentGetTool{port: deps.Content})
		registry.addChange(&contentCreateDraftTool{port: deps.Content})
	}
	if deps.Comments != nil {
		registry.addRead(&commentListTool{port: deps.Comments})
		registry.addChange(&commentReplyTool{port: deps.Comments})
		registry.addChange(&commentModerateTool{port: deps.Comments})
	}
	if deps.PostTypes != nil {
		registry.addRead(&postTypeListTool{port: deps.PostTypes})
		registry.addRead(&postTypeGetTool{port: deps.PostTypes})
		registry.addChange(&postTypeCreateTool{port: deps.PostTypes})
		registry.addChange(&postTypeUpdateTool{port: deps.PostTypes})
		registry.addChange(&postTypeDeleteTool{port: deps.PostTypes})
	}
	return registry
}
