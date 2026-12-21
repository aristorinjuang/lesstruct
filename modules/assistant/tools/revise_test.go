package tools_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"slices"
	"testing"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	"github.com/aristorinjuang/lesstruct/modules/assistant/tools"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

var (
	stubKnownHooks        = []string{"before_save", "after_publish", "before_delete", "after_create", "after_unpublish", "on_plugin_loaded"}
	stubKnownCapabilities = []string{"http_get", "http_post", "db_query", "db_exec", "log_info", "log_error"}
	stubKnownSurfaces     = []string{"routes", "public_routes", "migrations", "posttypes", "roles", "themes", "admin"}
)

func (s *stubPorts) themeRevise(_ context.Context, name string, _ []string) (tools.ThemeInfo, error) {
	if s.reviseErr != nil {
		return tools.ThemeInfo{}, s.reviseErr
	}
	info, ok := s.themes[name]
	if !ok {
		return tools.ThemeInfo{}, errBoom
	}
	s.revisedThemes = append(s.revisedThemes, name)
	info.Revision = max(2, info.Revision+1)
	s.themes[name] = info
	return info, nil
}

func (s *stubPorts) themeRestore(_ context.Context, name string, number int) (tools.ThemeInfo, error) {
	info, ok := s.themes[name]
	if !ok {
		return tools.ThemeInfo{}, errBoom
	}
	s.restoredThemes = append(s.restoredThemes, fmt.Sprintf("%s:%d", name, number))
	info.Revision++
	s.themes[name] = info
	return info, nil
}

func (s *stubPorts) pluginList(_ context.Context) ([]tools.PluginInfo, error) {
	out := make([]tools.PluginInfo, 0, len(s.plugins))
	for _, plugin := range s.plugins {
		out = append(out, plugin)
	}
	return out, nil
}

func (s *stubPorts) pluginGet(_ context.Context, name string) (tools.PluginInfo, error) {
	info, ok := s.plugins[name]
	if !ok {
		return tools.PluginInfo{}, errBoom
	}
	return info, nil
}

func (s *stubPorts) pluginBuilt(_ context.Context, name string) (bool, error) {
	return s.builtPlugins[name], nil
}

func (s *stubPorts) pluginValidateBrief(_ context.Context, brief tools.PluginBrief) error {
	for _, hook := range brief.Hooks {
		if !slices.Contains(stubKnownHooks, hook) {
			return errors.New("invalid hooks")
		}
	}
	for _, capability := range brief.Capabilities {
		if !slices.Contains(stubKnownCapabilities, capability) {
			return errors.New("invalid capabilities")
		}
	}
	return nil
}

func (s *stubPorts) pluginGenerate(_ context.Context, brief tools.PluginBrief) (tools.PluginInfo, error) {
	s.generatedPlugins = append(s.generatedPlugins, brief)
	s.nextPlugin++
	info := tools.PluginInfo{Name: fmt.Sprintf("plugin-%d", s.nextPlugin), Language: "go", Hooks: brief.Hooks, Revision: 1}
	s.plugins[info.Name] = info
	return info, nil
}

func (s *stubPorts) pluginRevise(_ context.Context, name string, _ []string) (tools.PluginInfo, error) {
	if s.reviseErr != nil {
		return tools.PluginInfo{}, s.reviseErr
	}
	info, ok := s.plugins[name]
	if !ok {
		return tools.PluginInfo{}, errBoom
	}
	s.revisedPlugins = append(s.revisedPlugins, name)
	info.Revision = max(2, info.Revision+1)
	s.plugins[name] = info
	return info, nil
}

func (s *stubPorts) pluginRestore(_ context.Context, name string, number int) (tools.PluginInfo, error) {
	info, ok := s.plugins[name]
	if !ok {
		return tools.PluginInfo{}, errBoom
	}
	s.restoredPlugins = append(s.restoredPlugins, fmt.Sprintf("%s:%d", name, number))
	info.Revision++
	s.plugins[name] = info
	return info, nil
}

func (s *stubPorts) pluginDelete(_ context.Context, name string) error {
	s.deletedPlugins = append(s.deletedPlugins, name)
	delete(s.plugins, name)
	return nil
}

func (s *stubPorts) moduleList(_ context.Context) ([]tools.ModuleInfo, error) {
	out := make([]tools.ModuleInfo, 0, len(s.modules))
	for _, module := range s.modules {
		out = append(out, module)
	}
	return out, nil
}

func (s *stubPorts) moduleGet(_ context.Context, name string) (tools.ModuleInfo, error) {
	info, ok := s.modules[name]
	if !ok {
		return tools.ModuleInfo{}, errBoom
	}
	return info, nil
}

func (s *stubPorts) moduleApplied(_ context.Context, name string) (bool, error) {
	info, ok := s.modules[name]
	if !ok {
		return false, errBoom
	}
	return info.Applied, nil
}

func (s *stubPorts) moduleValidateBrief(_ context.Context, brief tools.ModuleBrief) error {
	for _, surface := range brief.Surfaces {
		if !slices.Contains(stubKnownSurfaces, surface) {
			return errors.New("invalid surfaces")
		}
	}
	return nil
}

func (s *stubPorts) moduleGenerate(_ context.Context, brief tools.ModuleBrief) (tools.ModuleInfo, error) {
	s.generatedModules = append(s.generatedModules, brief)
	s.nextModule++
	info := tools.ModuleInfo{Name: fmt.Sprintf("module%d", s.nextModule), Surfaces: brief.Surfaces, Revision: 1}
	s.modules[info.Name] = info
	return info, nil
}

func (s *stubPorts) moduleRevise(_ context.Context, name string, _ []string) (tools.ModuleInfo, error) {
	info, ok := s.modules[name]
	if !ok {
		return tools.ModuleInfo{}, errBoom
	}
	s.revisedModules = append(s.revisedModules, name)
	info.Revision = max(2, info.Revision+1)
	s.modules[name] = info
	return info, nil
}

func (s *stubPorts) moduleRestore(_ context.Context, name string, number int) (tools.ModuleInfo, error) {
	info, ok := s.modules[name]
	if !ok {
		return tools.ModuleInfo{}, errBoom
	}
	s.restoredModules = append(s.restoredModules, fmt.Sprintf("%s:%d", name, number))
	info.Revision++
	s.modules[name] = info
	return info, nil
}

func (s *stubPorts) moduleDelete(_ context.Context, name string) error {
	s.deletedModules = append(s.deletedModules, name)
	delete(s.modules, name)
	return nil
}

type pluginAdapter struct{ s *stubPorts }

func (a pluginAdapter) List(ctx context.Context) ([]tools.PluginInfo, error) {
	return a.s.pluginList(ctx)
}
func (a pluginAdapter) Get(ctx context.Context, name string) (tools.PluginInfo, error) {
	return a.s.pluginGet(ctx, name)
}
func (a pluginAdapter) Built(ctx context.Context, name string) (bool, error) {
	return a.s.pluginBuilt(ctx, name)
}
func (a pluginAdapter) ValidateBrief(ctx context.Context, brief tools.PluginBrief) error {
	return a.s.pluginValidateBrief(ctx, brief)
}
func (a pluginAdapter) Generate(ctx context.Context, _ assistantdomain.Actor, brief tools.PluginBrief) (tools.PluginInfo, error) {
	return a.s.pluginGenerate(ctx, brief)
}
func (a pluginAdapter) Revise(ctx context.Context, _ assistantdomain.Actor, name string, feedback []string) (tools.PluginInfo, error) {
	return a.s.pluginRevise(ctx, name, feedback)
}
func (a pluginAdapter) RestoreRevision(ctx context.Context, name string, number int) (tools.PluginInfo, error) {
	return a.s.pluginRestore(ctx, name, number)
}
func (a pluginAdapter) Delete(ctx context.Context, name string) error {
	return a.s.pluginDelete(ctx, name)
}

type moduleAdapter struct{ s *stubPorts }

func (a moduleAdapter) List(ctx context.Context) ([]tools.ModuleInfo, error) {
	return a.s.moduleList(ctx)
}
func (a moduleAdapter) Get(ctx context.Context, name string) (tools.ModuleInfo, error) {
	return a.s.moduleGet(ctx, name)
}
func (a moduleAdapter) Applied(ctx context.Context, name string) (bool, error) {
	return a.s.moduleApplied(ctx, name)
}
func (a moduleAdapter) ValidateBrief(ctx context.Context, brief tools.ModuleBrief) error {
	return a.s.moduleValidateBrief(ctx, brief)
}
func (a moduleAdapter) Generate(ctx context.Context, _ assistantdomain.Actor, brief tools.ModuleBrief) (tools.ModuleInfo, error) {
	return a.s.moduleGenerate(ctx, brief)
}
func (a moduleAdapter) Revise(ctx context.Context, _ assistantdomain.Actor, name string, feedback []string) (tools.ModuleInfo, error) {
	return a.s.moduleRevise(ctx, name, feedback)
}
func (a moduleAdapter) RestoreRevision(ctx context.Context, name string, number int) (tools.ModuleInfo, error) {
	return a.s.moduleRestore(ctx, name, number)
}
func (a moduleAdapter) Delete(ctx context.Context, name string) error {
	return a.s.moduleDelete(ctx, name)
}

func TestReviseTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts) error
		wantErr bool
	}{
		{
			name: "success - theme revise plan apply undo and stale fingerprint",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"candle-shop","feedback":["make the header smaller"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, args)
				require.NoError(t, err)
				assert.Equal(t, "theme:candle-shop:rev1", plan.Fingerprint)
				assert.Equal(t, assistantdomain.RiskMedium, plan.Risk)
				assert.Equal(t, `{"theme":"candle-shop"}`, string(plan.Preview))
				assert.Contains(t, string(plan.Undo), `"revision":1`)
				assert.Contains(t, string(plan.Changes), "make the header smaller")

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Contains(t, outcome.Label, "Revision 2 of candle-shop is ready")
				assert.Contains(t, string(outcome.Followups), "activate")
				assert.Contains(t, stub.revisedThemes, "candle-shop")

				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "theme:candle-shop:rev2", fp)
				assert.NotEqual(t, plan.Fingerprint, fp)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredThemes, "candle-shop:1")
				return nil
			},
		},
		{
			name:    "error - theme revise unknown theme",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, json.RawMessage(`{"name":"missing-shop","feedback":["x"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name: "error - theme revise bad feedback",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 1}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, json.RawMessage(`{"name":"candle-shop","feedback":[]}`))
				return err
			},
		},
		{
			name: "error - theme revise refuses the live theme",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Active: true, Revision: 1}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, json.RawMessage(`{"name":"candle-shop","feedback":["smaller header"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), "live right now")
				assert.Contains(t, err.Error(), "switch themes first")
				assert.NotContains(t, err.Error(), "THEME_DIR")
				assert.Empty(t, stub.revisedThemes)
				return err
			},
		},
		{
			name: "success - theme revise descriptor states the live-theme limit",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				descriptor, ok := reg.Descriptor(assistantdomain.ToolThemeRevise)
				require.True(t, ok)
				assert.Contains(t, descriptor.Purpose, "live/active theme cannot be revised")
				assert.Contains(t, descriptor.Purpose, "switch to another theme first")
				assert.Contains(t, descriptor.Purpose, "instead of calling this tool")
				assert.NotContains(t, descriptor.Purpose, "THEME_DIR")
				return nil
			},
		},
		{
			name:    "error - theme revise plan refuses an invalid theme name",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, json.RawMessage(`{"name":"Bad_Name","feedback":["x"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name:    "error - theme revise undo without a stored revision",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Result: json.RawMessage(`{"theme":"candle-shop","revision":2}`)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.restoredThemes)
				return err
			},
		},
		{
			name:    "error - plugin revise undo without a stored revision",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Result: json.RawMessage(`{"plugin":"my-plugin","revision":2}`)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.restoredPlugins)
				return err
			},
		},
		{
			name:    "error - module revise undo without a stored revision",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Result: json.RawMessage(`{"module":"forum","revision":2}`)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.restoredModules)
				return err
			},
		},
		{
			name: "success - plugin revise plan apply undo and stale fingerprint",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 3}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginRevise, args)
				require.NoError(t, err)
				assert.Equal(t, "plugin:my-plugin:rev3", plan.Fingerprint)
				assert.Equal(t, `{"plugin":"my-plugin"}`, string(plan.Preview))
				assert.Contains(t, string(plan.Undo), `"revision":3`)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Equal(t, "Revision 4 of my-plugin is ready — build it from the Plugins page", outcome.Label)
				assert.Empty(t, outcome.Link)

				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "plugin:my-plugin:rev4", fp)
				assert.NotEqual(t, plan.Fingerprint, fp)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredPlugins, "my-plugin:3")
				return nil
			},
		},
		{
			name:    "error - plugin revise unknown plugin",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginRevise, json.RawMessage(`{"name":"missing-plugin","feedback":["x"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name: "success - module revise plan apply undo and stale fingerprint",
			setup: func(stub *stubPorts) {
				stub.modules["forum"] = tools.ModuleInfo{Name: "forum", Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"forum","feedback":["add a health route"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleRevise, args)
				require.NoError(t, err)
				assert.Equal(t, "module:forum:rev1", plan.Fingerprint)
				assert.Equal(t, `{"module":"forum"}`, string(plan.Preview))
				assert.Contains(t, string(plan.Undo), `"revision":1`)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Equal(t, "Revision 2 of forum is ready — apply it from the Modules page", outcome.Label)
				assert.Empty(t, outcome.Link)

				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "module:forum:rev2", fp)
				assert.NotEqual(t, plan.Fingerprint, fp)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredModules, "forum:1")
				return nil
			},
		},
		{
			name:    "error - module revise unknown module",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleRevise, json.RawMessage(`{"name":"missingmod","feedback":["x"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name: "success - activate follow-up works on a revised theme",
			setup: func(stub *stubPorts) {
				stub.active = "default"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 2}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				proposal := assistantdomain.Proposal{
					Kind:      assistantdomain.ToolThemeRevise,
					Result:    json.RawMessage(`{"theme":"candle-shop","revision":2}`),
					Arguments: json.RawMessage(`{"name":"candle-shop","feedback":["x"]}`),
				}
				outcome, err := reg.ApplyFollowUp(context.Background(), actor(), proposal, assistantdomain.FollowUpActivate)
				require.NoError(t, err)
				assert.Equal(t, "candle-shop", stub.active)
				assert.Contains(t, outcome.Label, "live")
				return nil
			},
		},
		{
			name: "error - theme revise apply refuses a theme activated since plan",
			setup: func(stub *stubPorts) {
				stub.active = "candle-shop"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 1}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"candle-shop","feedback":["smaller header"]}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), "live right now")
				assert.Contains(t, err.Error(), "switch themes first")
				assert.NotContains(t, err.Error(), "THEME_DIR")
				assert.Empty(t, stub.revisedThemes)
				return err
			},
		},
		{
			name: "error - theme revise undo refuses the live theme as a conflict",
			setup: func(stub *stubPorts) {
				stub.active = "candle-shop"
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 2}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				proposal := assistantdomain.Proposal{
					Kind:   assistantdomain.ToolThemeRevise,
					Result: json.RawMessage(`{"theme":"candle-shop","revision":2}`),
					Undo:   json.RawMessage(`{"theme":"candle-shop","revision":1}`),
				}
				_, err := reg.UndoChange(context.Background(), actor(), proposal)
				assert.ErrorIs(t, err, assistantdomain.ErrThemeActive)
				assert.Empty(t, stub.restoredThemes)
				return err
			},
		},
		{
			name:    "error - plugin revise apply surfaces the generator failure",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				args := json.RawMessage(`{"name":"missing-plugin","feedback":["shorter log"]}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args})
				assert.ErrorIs(t, err, errBoom)
				assert.NotErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), "boom")
				return err
			},
		},
		{
			name:    "error - module revise undo surfaces a missing snapshot",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				proposal := assistantdomain.Proposal{
					Kind:   assistantdomain.ToolModuleRevise,
					Result: json.RawMessage(`{"module":"forum","revision":2}`),
					Undo:   json.RawMessage(`{"module":"forum","revision":1}`),
				}
				_, err := reg.UndoChange(context.Background(), actor(), proposal)
				assert.ErrorIs(t, err, errBoom)
				assert.NotErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.restoredModules)
				return err
			},
		},
		{
			name: "error - theme revise apply maps the theme-active sentinel to a validation error",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 1}
				stub.reviseErr = assistantdomain.ErrThemeActive
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"candle-shop","feedback":["smaller header"]}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.NotErrorIs(t, err, assistantdomain.ErrThemeActive)
				assert.Contains(t, err.Error(), "activate another theme first")
				return err
			},
		},
		{
			name: "error - plugin revise apply maps the model-unavailable sentinel",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 1}
				stub.reviseErr = assistantdomain.ErrModelUnavailable
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), "model is unavailable")
				return err
			},
		},
		{
			name: "error - plugin revise apply surfaces the adapter too-large validation error",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 1}
				stub.reviseErr = &assistantdomain.ValidationError{Message: "previous files are too large to revise"}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				_, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.NotErrorIs(t, err, assistantdomain.ErrModelUnavailable)
				assert.Contains(t, err.Error(), "too large to revise")
				return err
			},
		},
		{
			name: "success - theme fingerprint of a deleted theme never matches a plan",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				args := json.RawMessage(`{"name":"gone-shop","feedback":["smaller header"]}`)
				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "theme:gone-shop:rev0", fp)
				return nil
			},
		},
		{
			name: "success - plugin fingerprint of a deleted plugin never matches a plan",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				args := json.RawMessage(`{"name":"gone-plugin","feedback":["shorter log"]}`)
				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "plugin:gone-plugin:rev0", fp)
				return nil
			},
		},
		{
			name: "success - module fingerprint of a deleted module never matches a plan",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				args := json.RawMessage(`{"name":"gonemod","feedback":["add a health route"]}`)
				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "module:gonemod:rev0", fp)
				return nil
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			err := tt.run(t, catalog(stub), stub)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}

func TestThemeRevisePlanNotGenerated(t *testing.T) {
	tests := []struct {
		name    string
		source  string
		wantErr bool
	}{
		{
			name:    "error - manual theme refused at plan",
			source:  "manual",
			wantErr: true,
		},
		{
			name:    "error - uploaded theme refused at plan",
			source:  "upload",
			wantErr: true,
		},
		{
			name:    "success - generated theme plans",
			source:  "generated",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Source: tt.source, Revision: 1}
			reg := catalog(stub)
			_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, json.RawMessage(`{"name":"candle-shop","feedback":["smaller header"]}`))
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Contains(t, err.Error(), "only generated themes can be revised")
				assert.Empty(t, stub.revisedThemes)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestPluginReviseDescriptorAndBuiltLabels(t *testing.T) {
	tests := []struct {
		name    string
		built   bool
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts)
		wantErr bool
	}{
		{
			name: "success - descriptor states hooks capabilities http and db permissions are frozen",
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) {
				descriptor, ok := reg.Descriptor(assistantdomain.ToolPluginRevise)
				require.True(t, ok)
				assert.Contains(t, descriptor.Purpose, "Hooks, capabilities, HTTP patterns and DB permissions stay exactly as they are and cannot be changed by a revision")
			},
		},
		{
			name:  "success - built plugin apply and undo labels name the rebuild",
			built: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginRevise, args)
				require.NoError(t, err)
				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Contains(t, outcome.Label, "rebuild it from the Plugins page")

				undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, undone.Label, "restored")
				assert.Contains(t, undone.Label, "rebuild it from the Plugins page")
			},
		},
		{
			name:  "success - unbuilt plugin apply labels build and undo labels restore only",
			built: false,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginRevise, args)
				require.NoError(t, err)
				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				assert.Equal(t, "Revision 4 of my-plugin is ready — build it from the Plugins page", outcome.Label)

				undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Equal(t, "Plugin my-plugin restored", undone.Label)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 3}
			if tt.built {
				stub.builtPlugins["my-plugin"] = true
			}
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestModuleReviseUndoLabel(t *testing.T) {
	tests := []struct {
		name    string
		applied bool
		want    string
		wantErr bool
	}{
		{
			name:    "success - applied module undo names the apply step",
			applied: true,
			want:    "Module forum restored — apply it from the Modules page",
		},
		{
			name:    "success - unapplied module undo labels restore only",
			applied: false,
			want:    "Module forum restored",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			stub.modules["forum"] = tools.ModuleInfo{Name: "forum", Revision: 1, Applied: tt.applied}
			reg := catalog(stub)
			args := json.RawMessage(`{"name":"forum","feedback":["add a health route"]}`)
			plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleRevise, args)
			require.NoError(t, err)
			outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Arguments: args, Undo: plan.Undo})
			require.NoError(t, err)

			undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Result: outcome.Result, Undo: outcome.Undo})
			require.NoError(t, err)
			assert.Equal(t, tt.want, undone.Label)
			assert.Contains(t, stub.restoredModules, "forum:1")
		})
	}
}

func TestReviseUndoOfUndo(t *testing.T) {
	tests := []struct {
		name  string
		setup func(stub *stubPorts)
		run   func(t *testing.T, reg *tools.Registry, stub *stubPorts)
	}{
		{
			name: "success - theme undo of a superseded card restores the displaced revision",
			setup: func(stub *stubPorts) {
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"candle-shop","feedback":["make the header smaller"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolThemeRevise, args)
				require.NoError(t, err)
				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)
				// A later revision superseded the one this card produced.
				stub.themes["candle-shop"] = tools.ThemeInfo{Name: "candle-shop", Revision: 5}

				undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolThemeRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredThemes, "candle-shop:1")
				assert.Contains(t, string(undone.Undo), `"revision":5`)

				redone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ProposalUndo, Result: undone.Result, Undo: undone.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredThemes, "candle-shop:5")
				assert.Contains(t, string(redone.Undo), `"revision":`)
			},
		},
		{
			name: "success - plugin undo record restores the displaced revision",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 3}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"my-plugin","feedback":["shorter log"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginRevise, args)
				require.NoError(t, err)
				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)

				undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredPlugins, "my-plugin:3")
				assert.Contains(t, string(undone.Undo), `"revision":4`)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ProposalUndo, Result: undone.Result, Undo: undone.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredPlugins, "my-plugin:4")
			},
		},
		{
			name: "success - module undo record restores the displaced revision",
			setup: func(stub *stubPorts) {
				stub.modules["forum"] = tools.ModuleInfo{Name: "forum", Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) {
				args := json.RawMessage(`{"name":"forum","feedback":["add a health route"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleRevise, args)
				require.NoError(t, err)
				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Arguments: args, Undo: plan.Undo})
				require.NoError(t, err)

				undone, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleRevise, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredModules, "forum:1")
				assert.Contains(t, string(undone.Undo), `"revision":2`)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ProposalUndo, Result: undone.Result, Undo: undone.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.restoredModules, "forum:2")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			tt.setup(stub)
			tt.run(t, catalog(stub), stub)
		})
	}
}

func TestPluginModuleTools(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(stub *stubPorts)
		run     func(t *testing.T, reg *tools.Registry, stub *stubPorts) error
		wantErr bool
	}{
		{
			name: "success - plugin list get generate undo",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Language: "go", Hooks: []string{"before_save"}, Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				raw, err := reg.RunRead(context.Background(), actor(), assistantdomain.ToolPluginList, json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "my-plugin")
				raw, err = reg.RunRead(context.Background(), actor(), assistantdomain.ToolPluginGet, json.RawMessage(`{"name":"my-plugin"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "my-plugin")

				args := json.RawMessage(`{"description":"Uppercase titles","language":"go","hooks":["before_save"],"capabilities":["log_info"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginGenerate, args)
				require.NoError(t, err)
				assert.NotEmpty(t, plan.Fingerprint)
				fp, err := reg.CurrentFingerprint(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginGenerate, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, plan.Fingerprint, fp)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginGenerate, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "Plugin plugin-1 is ready — build it from the Plugins page", outcome.Label)
				assert.Empty(t, outcome.Link)
				require.Len(t, stub.generatedPlugins, 1)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginGenerate, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.deletedPlugins, "plugin-1")
				return nil
			},
		},
		{
			name: "error - plugin generate undo refuses a built plugin",
			setup: func(stub *stubPorts) {
				stub.plugins["my-plugin"] = tools.PluginInfo{Name: "my-plugin", Revision: 1}
				stub.builtPlugins["my-plugin"] = true
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolPluginGenerate, Result: json.RawMessage(`{"plugin":"my-plugin"}`), Undo: json.RawMessage(`{"plugin":"my-plugin","action":"delete"}`)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.deletedPlugins)
				return err
			},
		},
		{
			name: "error - module generate undo refuses an applied module",
			setup: func(stub *stubPorts) {
				stub.modules["forum"] = tools.ModuleInfo{Name: "forum", Applied: true, Revision: 1}
			},
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				_, err := reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleGenerate, Result: json.RawMessage(`{"module":"forum"}`), Undo: json.RawMessage(`{"module":"forum","action":"delete"}`)})
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				assert.Empty(t, stub.deletedModules)
				return err
			},
		},
		{
			name:    "error - plugin generate requires hooks",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginGenerate, json.RawMessage(`{"description":"x"}`))
				return err
			},
		},
		{
			name:    "error - plugin generate refuses an unknown hook at plan",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginGenerate, json.RawMessage(`{"description":"x","hooks":["bogus_hook"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name:    "error - plugin generate refuses an unknown capability at plan",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolPluginGenerate, json.RawMessage(`{"description":"x","hooks":["before_save"],"capabilities":["bogus_cap"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
		{
			name: "success - module list get generate undo",
			setup: func(stub *stubPorts) {
				stub.modules["forum"] = tools.ModuleInfo{Name: "forum", Surfaces: []string{"routes"}, Revision: 1}
			},
			run: func(t *testing.T, reg *tools.Registry, stub *stubPorts) error {
				raw, err := reg.RunRead(context.Background(), actor(), assistantdomain.ToolModuleList, json.RawMessage(`{}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "forum")
				raw, err = reg.RunRead(context.Background(), actor(), assistantdomain.ToolModuleGet, json.RawMessage(`{"name":"forum"}`))
				require.NoError(t, err)
				assert.Contains(t, string(raw), "forum")

				args := json.RawMessage(`{"description":"A forum module","surfaces":["routes"]}`)
				plan, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleGenerate, args)
				require.NoError(t, err)
				assert.NotEmpty(t, plan.Fingerprint)

				outcome, err := reg.ApplyChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleGenerate, Arguments: args})
				require.NoError(t, err)
				assert.Equal(t, "Module module1 is ready — apply it from the Modules page", outcome.Label)
				assert.Empty(t, outcome.Link)
				require.Len(t, stub.generatedModules, 1)

				_, err = reg.UndoChange(context.Background(), actor(), assistantdomain.Proposal{Kind: assistantdomain.ToolModuleGenerate, Result: outcome.Result, Undo: outcome.Undo})
				require.NoError(t, err)
				assert.Contains(t, stub.deletedModules, "module1")
				return nil
			},
		},
		{
			name:    "error - module get bad name",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.RunRead(context.Background(), actor(), assistantdomain.ToolModuleGet, json.RawMessage(`{"name":"Bad Name"}`))
				return err
			},
		},
		{
			name:    "error - module generate requires description",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleGenerate, json.RawMessage(`{"description":""}`))
				return err
			},
		},
		{
			name:    "error - module generate refuses an unknown surface at plan",
			wantErr: true,
			run: func(t *testing.T, reg *tools.Registry, _ *stubPorts) error {
				_, err := reg.PlanChange(context.Background(), actor(), assistantdomain.ToolModuleGenerate, json.RawMessage(`{"description":"x","surfaces":["bogus"]}`))
				assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			stub := newStubPorts()
			if tt.setup != nil {
				tt.setup(stub)
			}
			err := tt.run(t, catalog(stub), stub)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
		})
	}
}
