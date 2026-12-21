package tools

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

type reviseArgs struct {
	Name     string   `json:"name"`
	Feedback []string `json:"feedback"`
}

func revisionOf(revision int) int {
	return max(1, revision)
}

// reviseApplyError maps known sentinels to short owner-safe text for the
// apply path and passes every other error through unwrapped, so internal
// details never reach the owner: applyFailMessage shows the generic
// failure for those (the cause is logged by the domain service). The
// theme-active case must be a typed validation error here — it is the
// only shape applyFailMessage will show on the card, and a theme can
// become the live theme between plan and apply.
func reviseApplyError(err error) error {
	switch {
	case errors.Is(err, assistantdomain.ErrThemeActive):
		return invalidf("activate another theme first")
	case errors.Is(err, assistantdomain.ErrModelUnavailable):
		return invalidf("the model is unavailable; please try again later")
	default:
		return err
	}
}

// reviseUndoError maps known sentinels for the undo path, which the
// handler answers synchronously: a live theme stays the ErrThemeActive
// sentinel so it reads as a 409 conflict, not a validation failure.
func reviseUndoError(err error) error {
	switch {
	case errors.Is(err, assistantdomain.ErrThemeActive):
		return fmt.Errorf("%w: activate another theme first", assistantdomain.ErrThemeActive)
	default:
		return err
	}
}

func reviseChanges(kind, name string, feedback []string) json.RawMessage {
	changes := make([]map[string]any, 0, len(feedback))
	field := "theme"
	switch kind {
	case "plugin":
		field = "plugin"
	case "module":
		field = "module"
	}
	for _, item := range feedback {
		changes = append(changes, map[string]any{"action": "revise", field: name, "feedback": item})
	}
	return marshalChanges(changes)
}

// validateReviseArgs decodes and validates one revise request's
// arguments: a slug-shaped name plus the feedback contract.
func validateReviseArgs(args json.RawMessage) (reviseArgs, error) {
	var parsed reviseArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return reviseArgs{}, err
	}
	parsed.Name = strings.TrimSpace(parsed.Name)
	if parsed.Name == "" {
		return reviseArgs{}, invalidf("name is required")
	}
	feedback, err := validateFeedback(parsed.Feedback)
	if err != nil {
		return reviseArgs{}, err
	}
	parsed.Feedback = feedback
	return parsed, nil
}

// themeReviseTool is the change tool theme.revise.
type themeReviseTool struct {
	port ThemePort
}

// Descriptor returns the theme.revise tool descriptor.
func (t *themeReviseTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolThemeRevise,
		Purpose: "Revise an installed theme from feedback: applies exactly the requested changes, keeps everything else, and installs a new revision. Takes a minute or so. The live/active theme cannot be revised: if the owner asks to revise the currently active theme, answer in text that they need to switch to another theme first and then ask again, instead of calling this tool.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"name":"candle-shop","feedback":["make the header smaller"]}`),
	}
}

func (t *themeReviseTool) lookup(ctx context.Context, name string) (ThemeInfo, bool, error) {
	themes, err := t.port.List(ctx)
	if err != nil {
		return ThemeInfo{}, false, err
	}
	for _, theme := range themes {
		if theme.Name == name {
			return theme, true, nil
		}
	}
	return ThemeInfo{}, false, nil
}

func (t *themeReviseTool) current(ctx context.Context, name string) (ThemeInfo, error) {
	theme, found, err := t.lookup(ctx, name)
	if err != nil {
		return ThemeInfo{}, err
	}
	if !found {
		return ThemeInfo{}, invalidf("theme %s not found", name)
	}
	return theme, nil
}

// Plan checks the theme exists and pins the proposal to its revision.
func (t *themeReviseTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return Plan{}, err
	}
	if err := validateThemeName(parsed.Name); err != nil {
		return Plan{}, err
	}
	current, err := t.current(ctx, parsed.Name)
	if err != nil {
		return Plan{}, err
	}
	if current.Active {
		return Plan{}, invalidf("%s is live right now, so it can't be revised here — switch themes first", parsed.Name)
	}
	// Only generated themes are revised: a manual or uploaded theme can
	// carry binary assets and trusted inline scripts the model round
	// trip cannot preserve. An empty source is a pre-provenance theme,
	// which the generator store reads as generated.
	if current.Source != "" && current.Source != sourceGenerated {
		return Plan{}, invalidf("%s was not generated here, so it can't be revised — only generated themes can be revised", parsed.Name)
	}
	revision := revisionOf(current.Revision)
	return Plan{
		Kind:        assistantdomain.ToolThemeRevise,
		Title:       "Revise theme " + parsed.Name,
		Summary:     "Applies your requested changes as a new revision. Everything else stays as it is. This takes a minute or so and does not change the live site.",
		Changes:     reviseChanges("theme", parsed.Name, parsed.Feedback),
		Preview:     marshalChanges(map[string]any{"theme": parsed.Name}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: fmt.Sprintf("theme:%s:rev%d", parsed.Name, revision),
		Undo:        marshalChanges(map[string]any{"theme": parsed.Name, "revision": revision}),
	}, nil
}

// Fingerprint re-derives the theme's current revision marker. A theme
// deleted since the plan answers a marker no plan can carry (plans pin
// revision 1 or later), so confirm reports stale_proposal, not a plain
// invalid request.
func (t *themeReviseTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return "", err
	}
	current, found, err := t.lookup(ctx, parsed.Name)
	if err != nil {
		return "", err
	}
	if !found {
		return fmt.Sprintf("theme:%s:rev0", parsed.Name), nil
	}
	return fmt.Sprintf("theme:%s:rev%d", parsed.Name, revisionOf(current.Revision)), nil
}

// Apply installs the revision and offers activation as a follow-up.
func (t *themeReviseTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := validateReviseArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	active, err := t.port.Active(ctx)
	if err != nil {
		return Outcome{}, err
	}
	if active == parsed.Name {
		return Outcome{}, invalidf("%s is live right now, so it can't be revised here — switch themes first", parsed.Name)
	}
	info, err := t.port.Revise(ctx, actor, parsed.Name, parsed.Feedback)
	if err != nil {
		return Outcome{}, reviseApplyError(err)
	}
	previous := revisionOf(info.Revision) - 1
	if fromUndo, ok := resultInt(proposal.Undo, "revision"); ok && fromUndo >= 1 {
		previous = fromUndo
	}
	return Outcome{
		Label:  fmt.Sprintf("Revision %d of %s is ready", info.Revision, info.Name),
		Result: marshalChanges(map[string]any{"theme": info.Name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"theme": info.Name, "revision": previous}),
		Followups: marshalChanges([]map[string]any{{
			"action": assistantdomain.FollowUpActivate,
			"label":  "Activate",
			"theme":  info.Name,
		}}),
	}, nil
}

// Undo restores the revision the proposal was planned against.
func (t *themeReviseTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "theme")
	if name == "" {
		name, _ = resultField(proposal.Undo, "theme")
	}
	previous, ok := resultInt(proposal.Undo, "revision")
	if name == "" || !ok || previous < 1 {
		return Outcome{}, invalidf("previous theme revision is missing")
	}
	// A live theme cannot be revised (the store refuses it): say so as
	// a conflict the owner can act on, not as an internal error.
	active, err := t.port.Active(ctx)
	if err != nil {
		return Outcome{}, err
	}
	if active == name {
		return Outcome{}, fmt.Errorf("%w: activate another theme first", assistantdomain.ErrThemeActive)
	}
	// The undo record carries the revision this undo displaces, so
	// undoing the undo brings it back.
	displaced, _ := resultInt(proposal.Result, "revision")
	if current, found, lookupErr := t.lookup(ctx, name); lookupErr == nil && found {
		displaced = revisionOf(current.Revision)
	}
	info, err := t.port.RestoreRevision(ctx, name, previous)
	if err != nil {
		return Outcome{}, reviseUndoError(err)
	}
	return Outcome{
		Label:  fmt.Sprintf("Theme %s restored", name),
		Result: marshalChanges(map[string]any{"theme": name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"theme": name, "revision": displaced}),
	}, nil
}

// pluginReviseTool is the change tool plugin.revise.
type pluginReviseTool struct {
	port PluginPort
}

// Descriptor returns the plugin.revise tool descriptor.
func (t *pluginReviseTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPluginRevise,
		Purpose: "Revise an installed plugin project from feedback: applies exactly the requested changes, keeps everything else, and installs a new revision. Takes a minute or so; the plugin is not built automatically. Hooks, capabilities, HTTP patterns and DB permissions stay exactly as they are and cannot be changed by a revision.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"name":"my-plugin","feedback":["log a shorter message"]}`),
	}
}

func (t *pluginReviseTool) lookup(ctx context.Context, name string) (PluginInfo, bool, error) {
	plugins, err := t.port.List(ctx)
	if err != nil {
		return PluginInfo{}, false, err
	}
	for _, plugin := range plugins {
		if plugin.Name == name {
			return plugin, true, nil
		}
	}
	return PluginInfo{}, false, nil
}

func (t *pluginReviseTool) current(ctx context.Context, name string) (PluginInfo, error) {
	plugin, found, err := t.lookup(ctx, name)
	if err != nil {
		return PluginInfo{}, err
	}
	if !found {
		return PluginInfo{}, invalidf("plugin %s not found", name)
	}
	return plugin, nil
}

// Plan checks the plugin exists and pins the proposal to its revision.
func (t *pluginReviseTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return Plan{}, err
	}
	current, err := t.current(ctx, parsed.Name)
	if err != nil {
		return Plan{}, err
	}
	revision := revisionOf(current.Revision)
	return Plan{
		Kind:        assistantdomain.ToolPluginRevise,
		Title:       "Revise plugin " + parsed.Name,
		Summary:     "Applies your requested changes as a new revision. Everything else stays as it is. This takes a minute or so; build it from the Plugins page afterwards.",
		Changes:     reviseChanges("plugin", parsed.Name, parsed.Feedback),
		Preview:     marshalChanges(map[string]any{"plugin": parsed.Name}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: fmt.Sprintf("plugin:%s:rev%d", parsed.Name, revision),
		Undo:        marshalChanges(map[string]any{"plugin": parsed.Name, "revision": revision}),
	}, nil
}

// Fingerprint re-derives the plugin's current revision marker. A plugin
// deleted since the plan answers a marker no plan can carry (plans pin
// revision 1 or later), so confirm reports stale_proposal, not a plain
// invalid request.
func (t *pluginReviseTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return "", err
	}
	current, found, err := t.lookup(ctx, parsed.Name)
	if err != nil {
		return "", err
	}
	if !found {
		return fmt.Sprintf("plugin:%s:rev0", parsed.Name), nil
	}
	return fmt.Sprintf("plugin:%s:rev%d", parsed.Name, revisionOf(current.Revision)), nil
}

// Apply installs the revision; building stays on the Plugins page. A
// plugin with a built .wasm keeps serving the stale build after its
// source swaps, so its card names the rebuild.
func (t *pluginReviseTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := validateReviseArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	built, err := t.port.Built(ctx, parsed.Name)
	if err != nil {
		return Outcome{}, err
	}
	info, err := t.port.Revise(ctx, actor, parsed.Name, parsed.Feedback)
	if err != nil {
		return Outcome{}, reviseApplyError(err)
	}
	previous := revisionOf(info.Revision) - 1
	if fromUndo, ok := resultInt(proposal.Undo, "revision"); ok && fromUndo >= 1 {
		previous = fromUndo
	}
	label := fmt.Sprintf("Revision %d of %s is ready — build it from the Plugins page", info.Revision, info.Name)
	if built {
		label = fmt.Sprintf("Revision %d of %s is ready — rebuild it from the Plugins page", info.Revision, info.Name)
	}
	return Outcome{
		Label:  label,
		Result: marshalChanges(map[string]any{"plugin": info.Name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"plugin": info.Name, "revision": previous}),
	}, nil
}

// Undo restores the revision the proposal was planned against.
func (t *pluginReviseTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "plugin")
	if name == "" {
		name, _ = resultField(proposal.Undo, "plugin")
	}
	previous, ok := resultInt(proposal.Undo, "revision")
	if name == "" || !ok || previous < 1 {
		return Outcome{}, invalidf("previous plugin revision is missing")
	}
	built, err := t.port.Built(ctx, name)
	if err != nil {
		return Outcome{}, err
	}
	// The undo record carries the revision this undo displaces, so
	// undoing the undo brings it back.
	displaced, _ := resultInt(proposal.Result, "revision")
	if current, found, lookupErr := t.lookup(ctx, name); lookupErr == nil && found {
		displaced = revisionOf(current.Revision)
	}
	info, err := t.port.RestoreRevision(ctx, name, previous)
	if err != nil {
		return Outcome{}, reviseUndoError(err)
	}
	label := fmt.Sprintf("Plugin %s restored", name)
	if built {
		label = fmt.Sprintf("Plugin %s restored — rebuild it from the Plugins page", name)
	}
	return Outcome{
		Label:  label,
		Result: marshalChanges(map[string]any{"plugin": name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"plugin": name, "revision": displaced}),
	}, nil
}

// moduleReviseTool is the change tool module.revise.
type moduleReviseTool struct {
	port ModulePort
}

// Descriptor returns the module.revise tool descriptor.
func (t *moduleReviseTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolModuleRevise,
		Purpose: "Revise an installed module project from feedback: applies exactly the requested changes, keeps everything else, and installs a new revision. Takes a minute or so; the module is not applied automatically.",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		UsesAI:  true,
		Example: json.RawMessage(`{"name":"forum","feedback":["add a health route"]}`),
	}
}

func (t *moduleReviseTool) lookup(ctx context.Context, name string) (ModuleInfo, bool, error) {
	modules, err := t.port.List(ctx)
	if err != nil {
		return ModuleInfo{}, false, err
	}
	for _, module := range modules {
		if module.Name == name {
			return module, true, nil
		}
	}
	return ModuleInfo{}, false, nil
}

func (t *moduleReviseTool) current(ctx context.Context, name string) (ModuleInfo, error) {
	module, found, err := t.lookup(ctx, name)
	if err != nil {
		return ModuleInfo{}, err
	}
	if !found {
		return ModuleInfo{}, invalidf("module %s not found", name)
	}
	return module, nil
}

// Plan checks the module exists and pins the proposal to its revision.
func (t *moduleReviseTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return Plan{}, err
	}
	current, err := t.current(ctx, parsed.Name)
	if err != nil {
		return Plan{}, err
	}
	revision := revisionOf(current.Revision)
	return Plan{
		Kind:        assistantdomain.ToolModuleRevise,
		Title:       "Revise module " + parsed.Name,
		Summary:     "Applies your requested changes as a new revision. Everything else stays as it is. This takes a minute or so; apply it from the Modules page afterwards.",
		Changes:     reviseChanges("module", parsed.Name, parsed.Feedback),
		Preview:     marshalChanges(map[string]any{"module": parsed.Name}),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: fmt.Sprintf("module:%s:rev%d", parsed.Name, revision),
		Undo:        marshalChanges(map[string]any{"module": parsed.Name, "revision": revision}),
	}, nil
}

// Fingerprint re-derives the module's current revision marker. A module
// deleted since the plan answers a marker no plan can carry (plans pin
// revision 1 or later), so confirm reports stale_proposal, not a plain
// invalid request.
func (t *moduleReviseTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := validateReviseArgs(args)
	if err != nil {
		return "", err
	}
	current, found, err := t.lookup(ctx, parsed.Name)
	if err != nil {
		return "", err
	}
	if !found {
		return fmt.Sprintf("module:%s:rev0", parsed.Name), nil
	}
	return fmt.Sprintf("module:%s:rev%d", parsed.Name, revisionOf(current.Revision)), nil
}

// Apply installs the revision; applying stays on the Modules page.
func (t *moduleReviseTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := validateReviseArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	info, err := t.port.Revise(ctx, actor, parsed.Name, parsed.Feedback)
	if err != nil {
		return Outcome{}, reviseApplyError(err)
	}
	previous := revisionOf(info.Revision) - 1
	if fromUndo, ok := resultInt(proposal.Undo, "revision"); ok && fromUndo >= 1 {
		previous = fromUndo
	}
	return Outcome{
		Label:  fmt.Sprintf("Revision %d of %s is ready — apply it from the Modules page", info.Revision, info.Name),
		Result: marshalChanges(map[string]any{"module": info.Name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"module": info.Name, "revision": previous}),
	}, nil
}

// Undo restores the revision the proposal was planned against.
func (t *moduleReviseTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	name, _ := resultField(proposal.Result, "module")
	if name == "" {
		name, _ = resultField(proposal.Undo, "module")
	}
	previous, ok := resultInt(proposal.Undo, "revision")
	if name == "" || !ok || previous < 1 {
		return Outcome{}, invalidf("previous module revision is missing")
	}
	applied, err := t.port.Applied(ctx, name)
	if err != nil {
		return Outcome{}, err
	}
	// The undo record carries the revision this undo displaces, so
	// undoing the undo brings it back.
	displaced, _ := resultInt(proposal.Result, "revision")
	if current, found, lookupErr := t.lookup(ctx, name); lookupErr == nil && found {
		displaced = revisionOf(current.Revision)
	}
	info, err := t.port.RestoreRevision(ctx, name, previous)
	if err != nil {
		return Outcome{}, reviseUndoError(err)
	}
	label := fmt.Sprintf("Module %s restored", name)
	if applied {
		label = fmt.Sprintf("Module %s restored — apply it from the Modules page", name)
	}
	return Outcome{
		Label:  label,
		Result: marshalChanges(map[string]any{"module": name, "revision": info.Revision}),
		Undo:   marshalChanges(map[string]any{"module": name, "revision": displaced}),
	}, nil
}
