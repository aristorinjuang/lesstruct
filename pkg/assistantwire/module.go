package assistantwire

import (
	"context"
	"errors"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
)

var _ assistanttools.ModulePort = (*AssistantModulePort)(nil)

// AssistantModulePort adapts the module generator service to the
// assistant's module tools. Generated projects stay inert source: the
// assistant never applies a module to the checkout.
type AssistantModulePort struct {
	service *modgendomain.Service
}

// List returns the installed-module projections.
func (p *AssistantModulePort) List(ctx context.Context) ([]assistanttools.ModuleInfo, error) {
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
func (p *AssistantModulePort) Get(ctx context.Context, name string) (assistanttools.ModuleInfo, error) {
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
func (p *AssistantModulePort) Applied(ctx context.Context, name string) (bool, error) {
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
func (p *AssistantModulePort) ValidateBrief(_ context.Context, brief assistanttools.ModuleBrief) error {
	return modgendomain.ValidateBrief(modgendomain.NewBrief(
		strings.TrimSpace(brief.Description),
		brief.Surfaces,
	))
}

// Generate generates and installs a module source project through the
// module generator service (validation gate and repair loop included).
func (p *AssistantModulePort) Generate(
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
func (p *AssistantModulePort) Revise(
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
func (p *AssistantModulePort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.ModuleInfo, error) {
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
func (p *AssistantModulePort) Delete(ctx context.Context, name string) error {
	_, err := p.service.Delete(ctx, name)
	return err
}

// NewAssistantModulePort builds the module port over the generator service.
func NewAssistantModulePort(service *modgendomain.Service) *AssistantModulePort {
	return &AssistantModulePort{service: service}
}
