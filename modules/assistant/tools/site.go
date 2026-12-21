package tools

import (
	"context"
	"encoding/json"
	"fmt"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

func applyBriefArgs(brief assistantdomain.SiteBrief, args briefArgs) assistantdomain.SiteBrief {
	if args.Business != nil {
		brief.Business = *args.Business
	}
	if args.Audience != nil {
		brief.Audience = *args.Audience
	}
	if args.Tone != nil {
		brief.Tone = *args.Tone
	}
	if args.Look != nil {
		brief.Look = *args.Look
	}
	if args.MustHave != nil {
		brief.MustHave = *args.MustHave
	}
	if args.Avoid != nil {
		brief.Avoid = *args.Avoid
	}
	return brief
}

func briefFingerprint(brief assistantdomain.SiteBrief) string {
	raw, _ := json.Marshal(brief)
	return fingerprintHash("brief:", string(raw))
}

type briefArgs struct {
	Business *string `json:"business"`
	Audience *string `json:"audience"`
	Tone     *string `json:"tone"`
	Look     *string `json:"look"`
	MustHave *string `json:"mustHave"`
	Avoid    *string `json:"avoid"`
}

// siteSummaryTool is the read tool site.summary.
type siteSummaryTool struct {
	port SitePort
}

func (t *siteSummaryTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "site.summary",
		Purpose: "Summarize this site: active theme, post types, and enabled features.",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run returns the site summary JSON.
func (t *siteSummaryTool) Run(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage) (json.RawMessage, error) {
	return t.port.Summary(ctx)
}

// siteGetBriefTool is the read tool site.get_brief.
type siteGetBriefTool struct {
	port SitePort
}

func (t *siteGetBriefTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "site.get_brief",
		Purpose: "Read the stored site brief (business, audience, tone, look, must-haves).",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run returns the site brief or an exists:false marker.
func (t *siteGetBriefTool) Run(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage) (json.RawMessage, error) {
	brief, err := t.port.GetBrief(ctx)
	if err != nil {
		return nil, err
	}
	if brief == nil {
		return json.RawMessage(`{"exists":false}`), nil
	}
	return marshalChanges(map[string]any{"exists": true, "brief": brief}), nil
}

// siteUpdateBriefTool is the change tool site.update_brief.
type siteUpdateBriefTool struct {
	port SitePort
}

func (t *siteUpdateBriefTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    "site.update_brief",
		Purpose: "Update fields of the site brief. Only fields present in arguments change.",
		Kind:    "change",
		Risk:    assistantdomain.RiskLow,
		Example: json.RawMessage(`{"business":"A candle shop","tone":"warm"}`),
	}
}

func (t *siteUpdateBriefTool) current(ctx context.Context) (assistantdomain.SiteBrief, error) {
	brief, err := t.port.GetBrief(ctx)
	if err != nil {
		return assistantdomain.SiteBrief{}, err
	}
	if brief == nil {
		return assistantdomain.SiteBrief{}, nil
	}
	return *brief, nil
}

func (t *siteUpdateBriefTool) changesFor(args briefArgs, current assistantdomain.SiteBrief) []map[string]any {
	type field struct {
		name    string
		value   *string
		current string
	}
	fields := []field{
		{"business", args.Business, current.Business},
		{"audience", args.Audience, current.Audience},
		{"tone", args.Tone, current.Tone},
		{"look", args.Look, current.Look},
		{"mustHave", args.MustHave, current.MustHave},
		{"avoid", args.Avoid, current.Avoid},
	}
	changes := make([]map[string]any, 0, len(fields))
	for _, item := range fields {
		if item.value != nil {
			changes = append(changes, map[string]any{
				"action": "update_field",
				"field":  item.name,
				"from":   item.current,
				"to":     *item.value,
			})
		}
	}
	return changes
}

// Plan lists each brief field before and after, changing nothing.
func (t *siteUpdateBriefTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	var parsed briefArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return Plan{}, err
	}
	for _, field := range []*string{parsed.Business, parsed.Audience, parsed.Tone, parsed.Look, parsed.MustHave, parsed.Avoid} {
		if field != nil && len([]rune(*field)) > assistantdomain.MaxBriefFieldChars {
			return Plan{}, invalidf("brief fields must be at most %d characters", assistantdomain.MaxBriefFieldChars)
		}
	}
	current, err := t.current(ctx)
	if err != nil {
		return Plan{}, err
	}
	changes := t.changesFor(parsed, current)
	return Plan{
		Kind:        "site.update_brief",
		Title:       "Update site brief",
		Summary:     fmt.Sprintf("Changes %d brief field(s).", len(changes)),
		Changes:     marshalChanges(changes),
		Risk:        assistantdomain.RiskLow,
		Fingerprint: briefFingerprint(current),
		Undo:        marshalChanges(current),
	}, nil
}

// Fingerprint hashes the brief the plan was made against.
func (t *siteUpdateBriefTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, _ json.RawMessage, _ json.RawMessage) (string, error) {
	current, err := t.current(ctx)
	if err != nil {
		return "", err
	}
	return briefFingerprint(current), nil
}

// Apply writes the merged brief.
func (t *siteUpdateBriefTool) Apply(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var parsed briefArgs
	if err := decodeStrict(proposal.Arguments, &parsed); err != nil {
		return Outcome{}, err
	}
	current, err := t.current(ctx)
	if err != nil {
		return Outcome{}, err
	}
	merged := applyBriefArgs(current, parsed)
	if err := t.port.PutBrief(ctx, merged, actor.UserID); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Site brief updated",
		Result: marshalChanges(map[string]any{"brief": merged}),
		Undo:   proposal.Undo,
	}, nil
}

// Undo restores the brief captured at plan time.
func (t *siteUpdateBriefTool) Undo(ctx context.Context, actor assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var brief assistantdomain.SiteBrief
	if len(proposal.Undo) > 0 {
		if err := json.Unmarshal(proposal.Undo, &brief); err != nil {
			return Outcome{}, invalidf("stored undo is not a brief")
		}
	}
	if err := t.port.PutBrief(ctx, brief, actor.UserID); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Site brief restored",
		Result: marshalChanges(map[string]any{"brief": brief}),
	}, nil
}
