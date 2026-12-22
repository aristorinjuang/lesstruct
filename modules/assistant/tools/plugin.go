package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

const (
	// pluginHooksList names every hook a generated plugin may
	// implement, for the descriptor and the required-hooks message.
	pluginHooksList = "before_save, after_publish, before_delete, after_create, after_unpublish, on_plugin_loaded"
)

var pluginNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,49}$`)

func validatePluginName(name string) error {
	if !pluginNamePattern.MatchString(name) {
		return invalidf("plugin name must be a lowercase slug of 2-50 characters")
	}
	return nil
}

func validateStringList(kind string, values []string, required bool) ([]string, error) {
	out := make([]string, 0, len(values))
	for _, value := range values {
		value = strings.TrimSpace(value)
		if value == "" {
			return nil, invalidf("%s entries must not be empty", kind)
		}
		out = append(out, value)
	}
	if required && len(out) == 0 {
		return nil, invalidf("%s is required", kind)
	}
	return out, nil
}

type pluginGenerateArgs struct {
	Description  string   `json:"description"`
	Language     string   `json:"language"`
	Hooks        []string `json:"hooks"`
	Capabilities []string `json:"capabilities"`
}

func (a pluginGenerateArgs) brief() PluginBrief {
	return PluginBrief(a)
}

func (a pluginGenerateArgs) fingerprint() string {
	parts := append([]string{a.Description, a.Language}, a.Hooks...)
	parts = append(parts, a.Capabilities...)
	return fingerprintHash("plugin-generate:", parts...)
}

func validatePluginGenerateArgs(args json.RawMessage) (pluginGenerateArgs, error) {
	var parsed pluginGenerateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return pluginGenerateArgs{}, err
	}
	parsed.Description = strings.TrimSpace(parsed.Description)
	if parsed.Description == "" || len([]rune(parsed.Description)) > maxBriefRunes {
		return pluginGenerateArgs{}, invalidf("description is required and must be at most %d characters", maxBriefRunes)
	}
	parsed.Language = strings.TrimSpace(parsed.Language)
	if parsed.Language != "" && !strings.EqualFold(parsed.Language, "go") {
		return pluginGenerateArgs{}, invalidf("language must be go")
	}
	if len(parsed.Hooks) == 0 {
		return pluginGenerateArgs{}, invalidf("hooks is required: give at least one of %s", pluginHooksList)
	}
	hooks, err := validateStringList("hooks", parsed.Hooks, true)
	if err != nil {
		return pluginGenerateArgs{}, err
	}
	parsed.Hooks = hooks
	capabilities, err := validateStringList("capabilities", parsed.Capabilities, false)
	if err != nil {
		return pluginGenerateArgs{}, err
	}
	parsed.Capabilities = capabilities
	return parsed, nil
}

// pluginListTool is the read tool plugin.list.
type pluginListTool struct {
	port PluginPort
}

// Descriptor returns the plugin.list tool descriptor.
func (t *pluginListTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPluginList,
		Purpose: "List generated plugin projects with language, hooks, and revision.",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run returns the installed plugins.
func (t *pluginListTool) Run(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage) (json.RawMessage, error) {
	plugins, err := t.port.List(ctx)
	if err != nil {
		return nil, err
	}
	if plugins == nil {
		plugins = []PluginInfo{}
	}
	return marshalChanges(plugins), nil
}

// pluginGetTool is the read tool plugin.get.
type pluginGetTool struct {
	port PluginPort
}

// Descriptor returns the plugin.get tool descriptor.
func (t *pluginGetTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPluginGet,
		Purpose: "Inspect one generated plugin project by name.",
		Kind:    "read",
		Example: json.RawMessage(`{"name":"my-plugin"}`),
	}
}

// Run returns one plugin.
func (t *pluginGetTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		Name string `json:"name"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	if err := validatePluginName(parsed.Name); err != nil {
		return nil, err
	}
	info, err := t.port.Get(ctx, parsed.Name)
	if err != nil {
		return nil, err
	}
	return marshalChanges(info), nil
}

// pluginGenerateTool is the change tool plugin.generate.
type pluginGenerateTool struct {
	port PluginPort
}

// Descriptor returns the plugin.generate tool descriptor.
func (t *pluginGenerateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPluginGenerate,
		Purpose: "Generate a new plugin project from a description. Hooks are required: give at least one of " + pluginHooksList + ". Takes a minute or so; the plugin is not built automatically.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"description":"Uppercase titles before save","language":"go","hooks":["before_save"],"capabilities":["log_info"]}`),
	}
}

// Plan validates the brief without generating anything.
func (t *pluginGenerateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := validatePluginGenerateArgs(args)
	if err != nil {
		return Plan{}, err
	}
	if err := t.port.ValidateBrief(ctx, parsed.brief()); err != nil {
		return Plan{}, invalidf("%v", err)
	}
	return Plan{
		Kind:        assistantdomain.ToolPluginGenerate,
		Title:       "Generate plugin",
		Summary:     "Generates a new plugin project from your description. This takes a minute or so; build it from the Plugins page afterwards.",
		Changes:     marshalChanges([]map[string]any{{"action": "create", "description": parsed.Description, "hooks": parsed.Hooks}}),
		Preview:     marshalChanges(map[string]any{"hooks": parsed.Hooks, "capabilities": parsed.Capabilities}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: parsed.fingerprint(),
	}, nil
}

// Fingerprint re-derives the brief hash.
func (t *pluginGenerateTool) Fingerprint(_ context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := validatePluginGenerateArgs(args)
	if err != nil {
		return "", err
	}
	return parsed.fingerprint(), nil
}

// Apply generates the plugin project.
func (t *pluginGenerateTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := validatePluginGenerateArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	info, err := t.port.Generate(ctx, actor, parsed.brief())
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  fmt.Sprintf("Plugin %s is ready — build it from the Plugins page", info.Name),
		Result: marshalChanges(map[string]any{"plugin": info.Name}),
		Undo:   marshalChanges(map[string]any{"plugin": info.Name, "action": "delete"}),
	}, nil
}

// Undo deletes the generated plugin project.
func (t *pluginGenerateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "plugin")
	if name == "" {
		name, _ = resultField(proposal.Undo, "plugin")
	}
	if name == "" {
		return Outcome{}, invalidf("generated plugin name is missing")
	}
	built, err := t.port.Built(ctx, name)
	if err != nil {
		return Outcome{}, err
	}
	if built {
		return Outcome{}, invalidf("plugin %s is built and installed; delete it from the Plugins page instead", name)
	}
	if err := t.port.Delete(ctx, name); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  fmt.Sprintf("Plugin %s removed", name),
		Result: marshalChanges(map[string]any{"plugin": name}),
	}, nil
}
