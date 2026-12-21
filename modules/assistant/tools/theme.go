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
	// minThemeNameRunes bounds the slug length from below, mirroring
	// the theme generator's ValidateThemeName (2–50 runes).
	minThemeNameRunes = 2
	// maxThemeNameRunes bounds the slug length from above.
	maxThemeNameRunes = 50
)

var themeNamePattern = regexp.MustCompile(`^[a-z0-9]+(-[a-z0-9]+)*$`)

func themeGenerateFingerprint(name string, exists bool) string {
	state := "new"
	if exists {
		state = "exists"
	}
	return "theme:" + name + ":" + state
}

type activateArgs struct {
	Name string `json:"name"`
}

type themeGenerateArgs struct {
	Name        string `json:"name"`
	Description string `json:"description"`
	Style       string `json:"style"`
}

func validateThemeName(name string) error {
	// Mirrors the theme generator's ValidateThemeName, which a pinned
	// generate brief must pass at apply time: refusing here keeps
	// Plan from confirming a name generation can never install.
	runes := len([]rune(name))
	if runes < minThemeNameRunes || runes > maxThemeNameRunes || !themeNamePattern.MatchString(name) || isReservedThemeName(name) {
		return invalidf("theme name must be a lowercase slug of 2-50 characters and not a reserved name")
	}
	return nil
}

func isReservedThemeName(name string) bool {
	switch name {
	case "default", "theme-default", "theme-storefront":
		return true
	default:
		return false
	}
}

// themeListTool is the read tool theme.list.
type themeListTool struct {
	port ThemePort
}

func (t *themeListTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "theme.list",
		Purpose: "List installed themes and which one is active.",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run returns the installed themes.
func (t *themeListTool) Run(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage) (json.RawMessage, error) {
	themes, err := t.port.List(ctx)
	if err != nil {
		return nil, err
	}
	if themes == nil {
		themes = []ThemeInfo{}
	}
	return marshalChanges(themes), nil
}

// themeGetTool is the read tool theme.get.
type themeGetTool struct {
	port ThemePort
}

func (t *themeGetTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "theme.get",
		Purpose: "Inspect one installed theme by name.",
		Kind:    "read",
		Example: json.RawMessage(`{"name":"candle-shop"}`),
	}
}

// Run returns one theme.
func (t *themeGetTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct {
		Name string `json:"name"`
	}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	if err := validateThemeName(parsed.Name); err != nil {
		return nil, err
	}
	info, err := t.port.Get(ctx, parsed.Name)
	if err != nil {
		return nil, err
	}
	return marshalChanges(info), nil
}

// themeGenerateTool is the change tool theme.generate.
type themeGenerateTool struct {
	port ThemePort
}

func (t *themeGenerateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolThemeGenerate,
		Purpose: "Generate and install a new theme from a description. Takes a minute or so; the theme is not activated automatically.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"name":"candle-shop","description":"A warm candle shop","style":"warm amber"}`),
	}
}

func (t *themeGenerateTool) exists(ctx context.Context, name string) (bool, error) {
	themes, err := t.port.List(ctx)
	if err != nil {
		return false, err
	}
	for _, theme := range themes {
		if theme.Name == name {
			return true, nil
		}
	}
	return false, nil
}

// Plan validates the brief without generating anything.
func (t *themeGenerateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed themeGenerateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	if err := validateThemeName(parsed.Name); err != nil {
		return Plan{}, err
	}
	parsed.Description = strings.TrimSpace(parsed.Description)
	if parsed.Description == "" || len([]rune(parsed.Description)) > 2000 {
		return Plan{}, invalidf("description is required and must be at most 2000 characters")
	}
	if len([]rune(parsed.Style)) > 500 {
		return Plan{}, invalidf("style must be at most 500 characters")
	}
	exists, err := t.exists(ctx, parsed.Name)
	if err != nil {
		return Plan{}, err
	}
	if exists {
		return Plan{}, invalidf("theme %s already exists", parsed.Name)
	}
	return Plan{
		Kind:        assistantdomain.ToolThemeGenerate,
		Title:       "Create theme " + parsed.Name,
		Summary:     "Generates a new theme from your description. This takes a minute or so and does not change the live site.",
		Changes:     marshalChanges([]map[string]any{{"action": "create", "theme": parsed.Name, "description": parsed.Description}}),
		Preview:     marshalChanges(map[string]any{"theme": parsed.Name}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: themeGenerateFingerprint(parsed.Name, exists),
		Undo:        marshalChanges(map[string]any{"theme": parsed.Name, "action": "delete"}),
	}, nil
}

// Fingerprint re-derives the exists/new marker for the requested name.
func (t *themeGenerateTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	var parsed themeGenerateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return "", err
	}
	exists, err := t.exists(ctx, parsed.Name)
	if err != nil {
		return "", err
	}
	return themeGenerateFingerprint(parsed.Name, exists), nil
}

// Apply generates and installs the theme, offering activation as a
// follow-up.
func (t *themeGenerateTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed themeGenerateArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	info, err := t.port.Generate(ctx, actor, ThemeBrief(parsed))
	if err != nil {
		return Outcome{}, err
	}
	if info.Name != parsed.Name {
		// The proposal, fingerprint, and card name the requested
		// theme; an install under any other name is removed rather
		// than reported as the one the owner confirmed.
		_ = t.port.Delete(ctx, info.Name)
		return Outcome{}, invalidf("generated theme %q does not match requested %q", info.Name, parsed.Name)
	}
	return Outcome{
		Label:  fmt.Sprintf("Theme %s is ready", info.Name),
		Result: marshalChanges(map[string]any{"theme": info.Name}),
		Undo:   marshalChanges(map[string]any{"theme": info.Name, "action": "delete"}),
		Followups: marshalChanges([]map[string]any{{
			"action": "activate",
			"label":  "Activate",
			"theme":  info.Name,
		}}),
	}, nil
}

// Undo deletes the generated theme.
func (t *themeGenerateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "theme")
	if name == "" {
		name, _ = resultField(proposal.Undo, "theme")
	}
	if name == "" {
		return Outcome{}, invalidf("generated theme name is missing")
	}
	// A live theme cannot be deleted (the store refuses it): say so
	// as a conflict the owner can act on, not as an internal error.
	active, err := t.port.Active(ctx)
	if err != nil {
		return Outcome{}, err
	}
	if active == name {
		return Outcome{}, fmt.Errorf("%w: activate another theme first", assistantdomain.ErrThemeActive)
	}
	if err := t.port.Delete(ctx, name); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: fmt.Sprintf("Theme %s removed", name)}, nil
}

// themeActivateTool is the change tool theme.activate.
type themeActivateTool struct {
	port ThemePort
}

func (t *themeActivateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolThemeActivate,
		Purpose: "Make an installed theme the live theme.",
		Kind:    "change",
		Risk:    assistantdomain.RiskLow,
		Example: json.RawMessage(`{"name":"candle-shop"}`),
	}
}

// Plan records the theme active now so Undo can bring it back.
func (t *themeActivateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed activateArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	if err := validateThemeName(parsed.Name); err != nil {
		return Plan{}, err
	}
	active, err := t.port.Active(ctx)
	if err != nil {
		return Plan{}, err
	}
	return Plan{
		Kind:        assistantdomain.ToolThemeActivate,
		Title:       "Activate theme " + parsed.Name,
		Summary:     "Makes this theme live for every visitor.",
		Changes:     marshalChanges([]map[string]any{{"action": "activate", "theme": parsed.Name, "previous": active}}),
		Preview:     marshalChanges(map[string]any{"theme": parsed.Name}),
		Risk:        assistantdomain.RiskLow,
		Fingerprint: "theme-active:" + active,
		Undo:        marshalChanges(map[string]any{"previous": active}),
	}, nil
}

// Fingerprint pins the plan to the currently active theme.
func (t *themeActivateTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage, _ json.RawMessage) (string, error) {
	active, err := t.port.Active(ctx)
	if err != nil {
		return "", err
	}
	return "theme-active:" + active, nil
}

// Apply activates the theme.
func (t *themeActivateTool) Apply(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed activateArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	if err := validateThemeName(parsed.Name); err != nil {
		return Outcome{}, err
	}
	previous, _ := resultField(proposal.Undo, "previous")
	if err := t.port.Activate(ctx, parsed.Name); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  fmt.Sprintf("Theme %s is live", parsed.Name),
		Result: marshalChanges(map[string]any{"theme": parsed.Name, "previous": previous}),
		Undo:   proposal.Undo,
	}, nil
}

// Undo brings back the theme that was active at plan time.
func (t *themeActivateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	previous, _ := resultField(proposal.Undo, "previous")
	if previous == "" {
		if err := t.port.Deactivate(ctx); err != nil {
			return Outcome{}, err
		}
		return Outcome{Label: "Live theme cleared"}, nil
	}
	if err := t.port.Activate(ctx, previous); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: fmt.Sprintf("Theme %s is live again", previous)}, nil
}
