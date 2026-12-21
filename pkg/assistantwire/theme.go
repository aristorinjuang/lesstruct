package assistantwire

import (
	"context"
	"errors"
	"fmt"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	assistanttools "github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
)

var _ assistanttools.ThemePort = (*AssistantThemePort)(nil)

// AssistantThemePort adapts the theme generator service and the
// config-backed activation store to the assistant's theme tools.
type AssistantThemePort struct {
	service    *themegendomain.Service
	activation ThemeActivation
	edition    themegendomain.Edition
	reloader   func(ctx context.Context) error
}

// List returns the installed-theme projections.
func (p *AssistantThemePort) List(ctx context.Context) ([]assistanttools.ThemeInfo, error) {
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
func (p *AssistantThemePort) Get(ctx context.Context, name string) (assistanttools.ThemeInfo, error) {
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
func (p *AssistantThemePort) Active(ctx context.Context) (string, error) {
	return p.activation.ActiveTheme(ctx), nil
}

// Generate generates and installs a theme through the theme generator
// service (validation gate and repair loop included).
func (p *AssistantThemePort) Generate(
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
func (p *AssistantThemePort) Revise(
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
func (p *AssistantThemePort) RestoreRevision(ctx context.Context, name string, number int) (assistanttools.ThemeInfo, error) {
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
func (p *AssistantThemePort) Activate(ctx context.Context, name string) error {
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
func (p *AssistantThemePort) Deactivate(ctx context.Context) error {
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
func (p *AssistantThemePort) Delete(ctx context.Context, name string) error {
	return p.service.Delete(ctx, name)
}

// NewAssistantThemePort builds the theme port over the generator service,
// the activation store, and the edition reloader.
func NewAssistantThemePort(
	service *themegendomain.Service,
	activation ThemeActivation,
	edition themegendomain.Edition,
	reloader func(ctx context.Context) error,
) *AssistantThemePort {
	return &AssistantThemePort{
		service:    service,
		activation: activation,
		edition:    edition,
		reloader:   reloader,
	}
}
