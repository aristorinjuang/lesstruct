package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"regexp"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

var moduleNamePattern = regexp.MustCompile(`^[a-z][a-z0-9]{1,43}$`)

func validateModuleName(name string) error {
	if !moduleNamePattern.MatchString(name) {
		return invalidf("module name must be 2-44 lowercase letters or digits and start with a letter")
	}
	return nil
}

type moduleGenerateArgs struct {
	Description string   `json:"description"`
	Surfaces    []string `json:"surfaces"`
}

func (a moduleGenerateArgs) brief() ModuleBrief {
	return ModuleBrief(a)
}

func (a moduleGenerateArgs) fingerprint() string {
	parts := append([]string{a.Description}, a.Surfaces...)
	return fingerprintHash("module-generate:", parts...)
}

func validateModuleGenerateArgs(args json.RawMessage) (moduleGenerateArgs, error) {
	var parsed moduleGenerateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return moduleGenerateArgs{}, err
	}
	parsed.Description = strings.TrimSpace(parsed.Description)
	if parsed.Description == "" || len([]rune(parsed.Description)) > maxBriefRunes {
		return moduleGenerateArgs{}, invalidf("description is required and must be at most %d characters", maxBriefRunes)
	}
	surfaces, err := validateStringList("surfaces", parsed.Surfaces, false)
	if err != nil {
		return moduleGenerateArgs{}, err
	}
	parsed.Surfaces = surfaces
	return parsed, nil
}

// moduleListTool is the read tool module.list.
type moduleListTool struct {
	port ModulePort
}

// Descriptor returns the module.list tool descriptor.
func (t *moduleListTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolModuleList,
		Purpose: "List generated module projects with surfaces, applied state, and revision.",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run returns the installed modules.
func (t *moduleListTool) Run(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage) (json.RawMessage, error) {
	modules, err := t.port.List(ctx)
	if err != nil {
		return nil, err
	}
	if modules == nil {
		modules = []ModuleInfo{}
	}
	return marshalChanges(modules), nil
}

// moduleGetTool is the read tool module.get.
type moduleGetTool struct {
	port ModulePort
}

// Descriptor returns the module.get tool descriptor.
func (t *moduleGetTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolModuleGet,
		Purpose: "Inspect one generated module project by name.",
		Kind:    "read",
		Example: json.RawMessage(`{"name":"forum"}`),
	}
}

// Run returns one module.
func (t *moduleGetTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		Name string `json:"name"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	if err := validateModuleName(parsed.Name); err != nil {
		return nil, err
	}
	info, err := t.port.Get(ctx, parsed.Name)
	if err != nil {
		return nil, err
	}
	return marshalChanges(info), nil
}

// moduleGenerateTool is the change tool module.generate.
type moduleGenerateTool struct {
	port ModulePort
}

// Descriptor returns the module.generate tool descriptor.
func (t *moduleGenerateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolModuleGenerate,
		Purpose: "Generate a new module project from a description. Takes a minute or so; the module is not applied automatically.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"description":"A forum module with routes and migrations","surfaces":["routes","migrations"]}`),
	}
}

// Plan validates the brief without generating anything.
func (t *moduleGenerateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := validateModuleGenerateArgs(args)
	if err != nil {
		return Plan{}, err
	}
	if err := t.port.ValidateBrief(ctx, parsed.brief()); err != nil {
		return Plan{}, invalidf("%v", err)
	}
	return Plan{
		Kind:        assistantdomain.ToolModuleGenerate,
		Title:       "Generate module",
		Summary:     "Generates a new module project from your description. This takes a minute or so; apply it from the Modules page afterwards.",
		Changes:     marshalChanges([]map[string]any{{"action": "create", "description": parsed.Description, "surfaces": parsed.Surfaces}}),
		Preview:     marshalChanges(map[string]any{"surfaces": parsed.Surfaces}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: parsed.fingerprint(),
	}, nil
}

// Fingerprint re-derives the brief hash.
func (t *moduleGenerateTool) Fingerprint(_ context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := validateModuleGenerateArgs(args)
	if err != nil {
		return "", err
	}
	return parsed.fingerprint(), nil
}

// Apply generates the module project.
func (t *moduleGenerateTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := validateModuleGenerateArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	info, err := t.port.Generate(ctx, actor, parsed.brief())
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  fmt.Sprintf("Module %s is ready — apply it from the Modules page", info.Name),
		Result: marshalChanges(map[string]any{"module": info.Name}),
		Undo:   marshalChanges(map[string]any{"module": info.Name, "action": "delete"}),
	}, nil
}

// Undo deletes the generated module project.
func (t *moduleGenerateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "module")
	if name == "" {
		name, _ = resultField(proposal.Undo, "module")
	}
	if name == "" {
		return Outcome{}, invalidf("generated module name is missing")
	}
	applied, err := t.port.Applied(ctx, name)
	if err != nil {
		return Outcome{}, err
	}
	if applied {
		return Outcome{}, invalidf("module %s is applied in the checkout; remove it from the Modules page instead", name)
	}
	if err := t.port.Delete(ctx, name); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  fmt.Sprintf("Module %s removed", name),
		Result: marshalChanges(map[string]any{"module": name}),
	}, nil
}
