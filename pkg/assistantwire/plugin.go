package assistantwire

import (
	"context"
	"errors"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
)

var _ assistanttools.PluginPort = (*AssistantPluginPort)(nil)

// AssistantPluginPort adapts the plugin generator service to the
// assistant's plugin tools. Generated projects stay inert source: the
// assistant never builds or installs a plugin.
type AssistantPluginPort struct {
	service *plugingendomain.Service
}

// List returns the installed-plugin projections.
func (p *AssistantPluginPort) List(ctx context.Context) ([]assistanttools.PluginInfo, error) {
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
func (p *AssistantPluginPort) Get(ctx context.Context, name string) (assistanttools.PluginInfo, error) {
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
func (p *AssistantPluginPort) Built(ctx context.Context, name string) (bool, error) {
	return p.service.Built(ctx, name)
}

// ValidateBrief checks a plugin generation brief against the plugin
// generator's brief contract (known hooks and capabilities).
func (p *AssistantPluginPort) ValidateBrief(_ context.Context, brief assistanttools.PluginBrief) error {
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
func (p *AssistantPluginPort) Generate(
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
func (p *AssistantPluginPort) Revise(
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
func (p *AssistantPluginPort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.PluginInfo, error) {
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
func (p *AssistantPluginPort) Delete(ctx context.Context, name string) error {
	return p.service.Delete(ctx, name)
}

// NewAssistantPluginPort builds the plugin port over the generator service.
func NewAssistantPluginPort(service *plugingendomain.Service) *AssistantPluginPort {
	return &AssistantPluginPort{service: service}
}
