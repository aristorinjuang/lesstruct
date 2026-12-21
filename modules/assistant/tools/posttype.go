package tools

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

const (
	// postTypeSourceRuntime is the only source a change tool may touch;
	// every other definition (built-in, config, module) is read-only.
	postTypeSourceRuntime = "runtime"

	// postTypeFingerprintPrefix opens every post type fingerprint, so a
	// fingerprint can never collide with another tool's.
	postTypeFingerprintPrefix = "posttype:"

	// postTypeAbsentState is the fingerprint part hashed when no post
	// type exists under a slug (a create plan, or a confirm recheck).
	postTypeAbsentState = "absent"

	// maxPostTypeListRunes bounds the posttype.list result to the
	// agent's tool-result budget (agent maxToolResultChars), leaving
	// room for the truncation marker so its cut cannot drop it.
	maxPostTypeListRunes = 6000
)

func postTypeFingerprint(info PostTypeInfo) string {
	raw, _ := json.Marshal(info)
	return fingerprintHash(postTypeFingerprintPrefix+info.Slug+":", string(raw))
}

// postTypeDeleteFingerprint pins a delete plan to the definition and the
// content count it was planned against, so posts added after the plan
// make the confirm stale instead of failing only at apply.
func postTypeDeleteFingerprint(info PostTypeInfo, count int) string {
	raw, _ := json.Marshal(info)
	return fingerprintHash(postTypeFingerprintPrefix+info.Slug+":", fmt.Sprintf("%s:%d", raw, count))
}

func postTypeCurrentFingerprint(ctx context.Context, port PostTypePort, slug string) (string, error) {
	types, err := port.List(ctx)
	if err != nil {
		return "", err
	}
	for _, info := range types {
		if info.Slug == slug {
			return postTypeFingerprint(info), nil
		}
	}
	return fingerprintHash(postTypeFingerprintPrefix+slug+":", postTypeAbsentState), nil
}

func postTypeFieldsBySlug(infos []FieldInfo) map[string]FieldInfo {
	bySlug := make(map[string]FieldInfo, len(infos))
	for _, info := range infos {
		bySlug[info.Slug] = info
	}
	return bySlug
}

// fieldListBySlug names the list (fields or systemFields) holding each
// field of one definition.
func fieldListBySlug(info PostTypeInfo) map[string]string {
	bySlug := make(map[string]string, len(info.Fields)+len(info.SystemFields))
	for _, field := range info.Fields {
		bySlug[field.Slug] = "fields"
	}
	for _, field := range info.SystemFields {
		bySlug[field.Slug] = "systemFields"
	}
	return bySlug
}

func allFields(info PostTypeInfo) []FieldInfo {
	return append(append([]FieldInfo{}, info.Fields...), info.SystemFields...)
}

func equalFloatPtr(a *float64, b *float64) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func equalIntPtr(a *int, b *int) bool {
	if a == nil || b == nil {
		return a == b
	}
	return *a == *b
}

func floatPtrValue(v *float64) any {
	if v == nil {
		return nil
	}
	return *v
}

func intPtrValue(v *int) any {
	if v == nil {
		return nil
	}
	return *v
}

func stringPtrValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

func boolPtrValue(v *bool) bool {
	if v == nil {
		return false
	}
	return *v
}

// postTypeArgs is one full post type definition as the model sends it
// (create) or the replacement definition (update). Description, NameID,
// DescriptionID, and Hidden are pointers so an omitted key (nil) is told
// apart from an explicit empty/false: on update, omitted values carry
// forward from the stored type (see fillOmitted).
type postTypeArgs struct {
	Name          string      `json:"name"`
	Slug          string      `json:"slug"`
	Description   *string     `json:"description"`
	NameID        *string     `json:"name_id"`
	DescriptionID *string     `json:"description_id"`
	Supports      []string    `json:"supports"`
	Fields        []FieldInfo `json:"fields"`
	SystemFields  []FieldInfo `json:"systemFields"`
	Hidden        *bool       `json:"hidden"`
}

func (a postTypeArgs) info() PostTypeInfo {
	return PostTypeInfo{
		Name:          strings.TrimSpace(a.Name),
		Slug:          strings.TrimSpace(a.Slug),
		Description:   stringPtrValue(a.Description),
		NameID:        stringPtrValue(a.NameID),
		DescriptionID: stringPtrValue(a.DescriptionID),
		Supports:      a.Supports,
		Fields:        a.Fields,
		SystemFields:  a.SystemFields,
		Hidden:        boolPtrValue(a.Hidden),
	}
}

// fillOmitted carries omitted fields forward from current: a nil
// description, name_id, description_id, or hidden keeps the stored
// value, and a nil fields or systemFields list keeps the stored list.
// Explicit values (including empty strings and false) are untouched.
func (a *postTypeArgs) fillOmitted(current PostTypeInfo) {
	if a.Description == nil {
		a.Description = &current.Description
	}
	if a.NameID == nil {
		a.NameID = &current.NameID
	}
	if a.DescriptionID == nil {
		a.DescriptionID = &current.DescriptionID
	}
	if a.Hidden == nil {
		a.Hidden = &current.Hidden
	}
	if a.Fields == nil {
		a.Fields = current.Fields
	}
	if a.SystemFields == nil {
		a.SystemFields = current.SystemFields
	}
}

type postTypeSlugArgs struct {
	Slug string `json:"slug"`
}

func decodePostTypeArgs(args json.RawMessage) (postTypeArgs, error) {
	var parsed postTypeArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return postTypeArgs{}, err
	}
	return parsed, nil
}

func decodePostTypeSlug(args json.RawMessage) (string, error) {
	var parsed postTypeSlugArgs
	if err := decodeStrict(args, &parsed); err != nil {
		return "", err
	}
	slug := strings.TrimSpace(parsed.Slug)
	if slug == "" {
		return "", invalidf("slug is required")
	}
	return slug, nil
}

// postTypeListTool is the read tool posttype.list.
type postTypeListTool struct {
	port PostTypePort
}

func (t *postTypeListTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPostTypeList,
		Purpose: "List post types with their fields, field types, and source. Use this before creating or changing a type so field slugs and types are exact; only runtime types can be changed.",
		Kind:    "read",
		Example: json.RawMessage(`{}`),
	}
}

// Run lists every post type with its fields.
func (t *postTypeListTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	var parsed struct{}
	if err := decodeStrict(args, &parsed); err != nil {
		return nil, err
	}
	types, err := t.port.List(ctx)
	if err != nil {
		return nil, err
	}
	if types == nil {
		types = []PostTypeInfo{}
	}
	raw := marshalChanges(types)
	runes := []rune(string(raw))
	if len(runes) > maxPostTypeListRunes {
		marker := "\n[truncated: post type list too long for one result, some types omitted; use posttype.get with a slug for a full definition]"
		budget := maxPostTypeListRunes - len([]rune(marker))
		return json.RawMessage(string(runes[:budget]) + marker), nil
	}
	return raw, nil
}

// postTypeGetTool is the read tool posttype.get.
type postTypeGetTool struct {
	port PostTypePort
}

func (t *postTypeGetTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPostTypeGet,
		Purpose: "Read one post type by slug, with every field's slug, label, type, and options.",
		Kind:    "read",
		Example: json.RawMessage(`{"slug":"recipe"}`),
	}
}

// Run returns one post type.
func (t *postTypeGetTool) Run(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (json.RawMessage, error) {
	slug, err := decodePostTypeSlug(args)
	if err != nil {
		return nil, err
	}
	info, err := t.port.Get(ctx, slug)
	if err != nil {
		return nil, err
	}
	return marshalChanges(info), nil
}

// postTypeCreateTool is the change tool posttype.create.
type postTypeCreateTool struct {
	port PostTypePort
}

func (t *postTypeCreateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPostTypeCreate,
		Purpose: "Create a new post type with typed fields. The type is usable at once; undo deletes it again while it is still empty.",
		Kind:    "change",
		Risk:    assistantdomain.RiskLow,
		Example: json.RawMessage(`{"name":"Recipe","slug":"recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"number","required":true},{"name":"Category","slug":"category","type":"select","options":["Pastry","Bread"]}]}`),
	}
}

func (t *postTypeCreateTool) exists(ctx context.Context, slug string) (bool, error) {
	types, err := t.port.List(ctx)
	if err != nil {
		return false, err
	}
	for _, info := range types {
		if info.Slug == slug {
			return true, nil
		}
	}
	return false, nil
}

// Plan validates the definition against the live registry without
// creating anything.
func (t *postTypeCreateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := decodePostTypeArgs(args)
	if err != nil {
		return Plan{}, err
	}
	info := parsed.info()
	if info.Slug == "" {
		return Plan{}, invalidf("slug is required")
	}
	exists, err := t.exists(ctx, info.Slug)
	if err != nil {
		return Plan{}, err
	}
	if exists {
		return Plan{}, invalidf("post type %s already exists", info.Slug)
	}
	if err := t.port.ValidateCreate(ctx, info); err != nil {
		return Plan{}, err
	}
	changes := []map[string]any{{
		"action": "create_post_type",
		"slug":   info.Slug,
		"name":   info.Name,
		"fields": len(allFields(info)),
	}}
	if !slices.Equal(info.Supports, []string{"title", "content"}) {
		changes = append(changes, map[string]any{"action": "create_post_type", "attribute": "supports", "to": info.Supports})
	}
	if info.Hidden {
		changes = append(changes, map[string]any{"action": "create_post_type", "attribute": "hidden", "to": true})
	}
	for _, field := range allFields(info) {
		changes = append(changes, map[string]any{
			"action":   "add_field",
			"field":    field.Slug,
			"label":    field.Name,
			"type":     field.Type,
			"required": field.Required,
		})
	}
	return Plan{
		Kind:        assistantdomain.ToolPostTypeCreate,
		Title:       "Create post type " + info.Name,
		Summary:     fmt.Sprintf("Creates the %s post type with %d field(s). It appears in the panel and the public type list at once.", info.Name, len(allFields(info))),
		Changes:     marshalChanges(changes),
		Preview:     marshalChanges(map[string]any{"postType": info.Slug, "fields": allFields(info)}),
		Risk:        assistantdomain.RiskLow,
		Fingerprint: fingerprintHash(postTypeFingerprintPrefix+info.Slug+":", postTypeAbsentState),
		Undo:        marshalChanges(map[string]any{"postType": info.Slug}),
	}, nil
}

// Fingerprint pins the plan to the slug still being free.
func (t *postTypeCreateTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := decodePostTypeArgs(args)
	if err != nil {
		return "", err
	}
	slug := strings.TrimSpace(parsed.Slug)
	exists, err := t.exists(ctx, slug)
	if err != nil {
		return "", err
	}
	if exists {
		info, err := t.port.Get(ctx, slug)
		if err != nil {
			return "", err
		}
		return postTypeFingerprint(info), nil
	}
	return fingerprintHash(postTypeFingerprintPrefix+slug+":", postTypeAbsentState), nil
}

// Apply creates the type and records the slug for undo.
func (t *postTypeCreateTool) Apply(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := decodePostTypeArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	created, err := t.port.Create(ctx, parsed.info())
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Post type " + created.Name + " created",
		Link:   "/post-types",
		Result: marshalChanges(map[string]any{"postType": created.Slug, "slug": created.Slug}),
		Undo:   marshalChanges(map[string]any{"postType": created.Slug}),
	}, nil
}

// Undo deletes the created type (the domain refuses while it has
// content, so a type already in use survives its undo).
func (t *postTypeCreateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	slug, ok := resultField(proposal.Result, "postType")
	if !ok {
		slug, ok = resultField(proposal.Undo, "postType")
	}
	if !ok || slug == "" {
		return Outcome{}, invalidf("created post type slug is missing")
	}
	if err := t.port.Delete(ctx, slug); err != nil {
		return Outcome{}, err
	}
	return Outcome{Label: "Post type " + slug + " deleted"}, nil
}

// postTypeUpdateTool is the change tool posttype.update.
type postTypeUpdateTool struct {
	port PostTypePort
}

func (t *postTypeUpdateTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPostTypeUpdate,
		Purpose: "Replace one runtime post type's definition (name, description, supports, fields). Fields may be added or relabelled; removing a field or changing its type is refused while posts hold values in it. Only runtime-created types can change — send the full new definition; omitted description, name_id, description_id, and hidden keep the stored values (send an explicit empty string or false to clear them).",
		Kind:    "change",
		Risk:    assistantdomain.RiskMedium,
		Example: json.RawMessage(`{"slug":"recipe","name":"Recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"number","required":true},{"name":"Story","slug":"story","type":"textarea"}]}`),
	}
}

// diffChanges lists what the update adds, changes, relabels, retypes,
// and removes — every attribute the replacement definition carries, so
// nothing applies silently. A removed or retyped field that still holds
// values refuses the plan with its count.
func (t *postTypeUpdateTool) diffChanges(ctx context.Context, current PostTypeInfo, proposed PostTypeInfo) ([]map[string]any, error) {
	changes := []map[string]any{}
	if current.Name != proposed.Name {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "name", "from": current.Name, "to": proposed.Name})
	}
	if current.Description != proposed.Description {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "description", "from": current.Description, "to": proposed.Description})
	}
	if current.NameID != proposed.NameID {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "name_id", "from": current.NameID, "to": proposed.NameID})
	}
	if current.DescriptionID != proposed.DescriptionID {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "description_id", "from": current.DescriptionID, "to": proposed.DescriptionID})
	}
	if !slices.Equal(current.Supports, proposed.Supports) {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "supports", "from": current.Supports, "to": proposed.Supports})
	}
	if current.Hidden != proposed.Hidden {
		changes = append(changes, map[string]any{"action": "update_post_type", "attribute": "hidden", "from": current.Hidden, "to": proposed.Hidden})
	}
	fieldCounts := map[string]int{}
	countsLoaded := false
	countFieldValues := func(fieldSlug string) (int, error) {
		if !countsLoaded {
			loaded, err := t.port.CountFieldValues(ctx, current.Slug)
			if err != nil {
				return 0, err
			}
			fieldCounts = loaded
			countsLoaded = true
		}
		return fieldCounts[fieldSlug], nil
	}
	currentBySlug := postTypeFieldsBySlug(allFields(current))
	proposedBySlug := postTypeFieldsBySlug(allFields(proposed))
	// A field with an unchanged schema may still move between the
	// fields and systemFields lists; membership alone is a change.
	currentListBySlug := fieldListBySlug(current)
	proposedListBySlug := fieldListBySlug(proposed)
	for _, field := range allFields(proposed) {
		before, kept := currentBySlug[field.Slug]
		if !kept {
			changes = append(changes, map[string]any{"action": "add_field", "field": field.Slug, "label": field.Name, "type": field.Type})
			continue
		}
		if from, to := currentListBySlug[field.Slug], proposedListBySlug[field.Slug]; from != to {
			changes = append(changes, map[string]any{"action": "move_field", "field": field.Slug, "from": from, "to": to})
		}
		if before.Type != field.Type {
			count, err := countFieldValues(field.Slug)
			if err != nil {
				return nil, err
			}
			if count > 0 {
				return nil, invalidf("field %s still has values on %d post(s); it cannot change type", field.Slug, count)
			}
			changes = append(changes, map[string]any{"action": "retype_field", "field": field.Slug, "from": before.Type, "to": field.Type, "posts": count})
		}
		if before.Name != field.Name {
			changes = append(changes, map[string]any{"action": "relabel_field", "field": field.Slug, "from": before.Name, "to": field.Name})
		}
		if before.Required != field.Required {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "required", "from": before.Required, "to": field.Required})
		}
		if !slices.Equal(before.Options, field.Options) {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "options", "from": before.Options, "to": field.Options})
		}
		if !equalFloatPtr(before.Min, field.Min) {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "min", "from": floatPtrValue(before.Min), "to": floatPtrValue(field.Min)})
		}
		if !equalFloatPtr(before.Max, field.Max) {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "max", "from": floatPtrValue(before.Max), "to": floatPtrValue(field.Max)})
		}
		if !equalIntPtr(before.MaxLength, field.MaxLength) {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "maxLength", "from": intPtrValue(before.MaxLength), "to": intPtrValue(field.MaxLength)})
		}
		if !equalIntPtr(before.MaxItems, field.MaxItems) {
			changes = append(changes, map[string]any{"action": "update_field", "field": field.Slug, "attribute": "maxItems", "from": intPtrValue(before.MaxItems), "to": intPtrValue(field.MaxItems)})
		}
	}
	for _, field := range allFields(current) {
		if _, kept := proposedBySlug[field.Slug]; kept {
			continue
		}
		count, err := countFieldValues(field.Slug)
		if err != nil {
			return nil, err
		}
		if count > 0 {
			return nil, invalidf("field %s still has values on %d post(s); it cannot be removed", field.Slug, count)
		}
		changes = append(changes, map[string]any{"action": "remove_field", "field": field.Slug, "type": field.Type, "posts": count})
	}
	return changes, nil
}

// Plan shows the field diff without changing anything.
func (t *postTypeUpdateTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	parsed, err := decodePostTypeArgs(args)
	if err != nil {
		return Plan{}, err
	}
	slug := strings.TrimSpace(parsed.Slug)
	if slug == "" {
		return Plan{}, invalidf("slug is required")
	}
	current, err := t.port.Get(ctx, slug)
	if err != nil {
		return Plan{}, err
	}
	if current.Source != postTypeSourceRuntime {
		return Plan{}, invalidf("only runtime-created post types can be updated; %s comes from %s", slug, current.Source)
	}
	parsed.fillOmitted(current)
	info := parsed.info()
	changes, err := t.diffChanges(ctx, current, info)
	if err != nil {
		return Plan{}, err
	}
	if len(changes) == 0 {
		return Plan{}, invalidf("post type %s already matches the proposed definition; nothing to change", info.Slug)
	}
	if err := t.port.ValidateUpdate(ctx, info.Slug, info); err != nil {
		return Plan{}, err
	}
	thing := "things"
	if len(changes) == 1 {
		thing = "thing"
	}
	return Plan{
		Kind:        assistantdomain.ToolPostTypeUpdate,
		Title:       "Update post type " + current.Name,
		Summary:     fmt.Sprintf("Changes %d %s in %s.", len(changes), thing, current.Name),
		Changes:     marshalChanges(changes),
		Risk:        assistantdomain.RiskMedium,
		Fingerprint: postTypeFingerprint(current),
		Undo:        marshalChanges(current),
	}, nil
}

// Fingerprint pins the plan to the current definition.
func (t *postTypeUpdateTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	parsed, err := decodePostTypeArgs(args)
	if err != nil {
		return "", err
	}
	return postTypeCurrentFingerprint(ctx, t.port, strings.TrimSpace(parsed.Slug))
}

// Apply stores the replacement definition. Omitted fields carry
// forward from the stored type (the confirm fingerprint check has
// already pinned it to the plan-time definition), mirroring Plan.
func (t *postTypeUpdateTool) Apply(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	parsed, err := decodePostTypeArgs(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	if parsed.Description == nil || parsed.NameID == nil || parsed.DescriptionID == nil || parsed.Hidden == nil || parsed.Fields == nil || parsed.SystemFields == nil {
		current, err := t.port.Get(ctx, strings.TrimSpace(parsed.Slug))
		if err != nil {
			return Outcome{}, err
		}
		parsed.fillOmitted(current)
	}
	info := parsed.info()
	updated, err := t.port.Update(ctx, info.Slug, info)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Post type " + updated.Name + " updated",
		Link:   "/post-types",
		Result: marshalChanges(map[string]any{"postType": updated.Slug, "slug": updated.Slug}),
		Undo:   proposal.Undo,
	}, nil
}

// Undo restores the definition captured at plan time.
func (t *postTypeUpdateTool) Undo(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	var previous PostTypeInfo
	if len(proposal.Undo) == 0 {
		return Outcome{}, invalidf("previous post type definition is missing")
	}
	if err := json.Unmarshal(proposal.Undo, &previous); err != nil {
		return Outcome{}, invalidf("stored undo is not a post type")
	}
	// The undo payload is the full definition captured at plan time, so
	// an absent or null fields/systemFields list means the type had
	// none — restore empty, never the domain's keep-current-on-nil.
	// Payloads stored before fields were always emitted carry no key
	// at all; both shapes land here as a nil slice.
	if previous.Fields == nil {
		previous.Fields = []FieldInfo{}
	}
	if previous.SystemFields == nil {
		previous.SystemFields = []FieldInfo{}
	}
	updated, err := t.port.Update(ctx, previous.Slug, previous)
	if err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Post type " + updated.Name + " restored",
		Result: marshalChanges(map[string]any{"postType": updated.Slug, "slug": updated.Slug}),
	}, nil
}

// postTypeDeleteTool is the change tool posttype.delete.
type postTypeDeleteTool struct {
	port PostTypePort
}

func (t *postTypeDeleteTool) Descriptor() Descriptor {
	return Descriptor{
		Name:    assistantdomain.ToolPostTypeDelete,
		Purpose: "Delete a runtime post type and its fields. Refused while posts of that type exist; only runtime-created types can be deleted. This cannot be undone.",
		Kind:    "change",
		Risk:    assistantdomain.RiskHigh,
		Example: json.RawMessage(`{"slug":"recipe"}`),
	}
}

// Plan refuses while content exists and names the count either way.
func (t *postTypeDeleteTool) Plan(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage) (Plan, error) {
	slug, err := decodePostTypeSlug(args)
	if err != nil {
		return Plan{}, err
	}
	current, err := t.port.Get(ctx, slug)
	if err != nil {
		return Plan{}, err
	}
	if current.Source != postTypeSourceRuntime {
		return Plan{}, invalidf("only runtime-created post types can be deleted; %s comes from %s", slug, current.Source)
	}
	count, err := t.port.CountByPostType(ctx, slug)
	if err != nil {
		return Plan{}, err
	}
	if count > 0 {
		return Plan{}, invalidf("post type %s still has %d post(s); remove or move them first", slug, count)
	}
	// The domain delete prechecks go beyond source and content: a
	// type configuration still names cannot be deleted either.
	// ValidateDelete refuses it here, at plan, instead of at confirm.
	if err := t.port.ValidateDelete(ctx, slug); err != nil {
		return Plan{}, err
	}
	fields := len(allFields(current))
	return Plan{
		Kind:        assistantdomain.ToolPostTypeDelete,
		Title:       "Delete post type " + current.Name,
		Summary:     fmt.Sprintf("Deletes the %s post type and its %d field(s). No posts use it yet. This cannot be undone.", current.Name, fields),
		Changes:     marshalChanges([]map[string]any{{"action": "delete_post_type", "slug": slug, "name": current.Name, "fields": fields, "posts": count}}),
		Risk:        assistantdomain.RiskHigh,
		Fingerprint: postTypeDeleteFingerprint(current, count),
	}, nil
}

// Fingerprint pins the plan to the current definition and content count.
func (t *postTypeDeleteTool) Fingerprint(ctx context.Context, _ assistantdomain.Actor, args json.RawMessage, _ json.RawMessage) (string, error) {
	slug, err := decodePostTypeSlug(args)
	if err != nil {
		return "", err
	}
	types, err := t.port.List(ctx)
	if err != nil {
		return "", err
	}
	for _, info := range types {
		if info.Slug == slug {
			count, err := t.port.CountByPostType(ctx, slug)
			if err != nil {
				return "", err
			}
			return postTypeDeleteFingerprint(info, count), nil
		}
	}
	return fingerprintHash(postTypeFingerprintPrefix+slug+":", postTypeAbsentState), nil
}

// Apply deletes the type.
func (t *postTypeDeleteTool) Apply(ctx context.Context, _ assistantdomain.Actor, proposal assistantdomain.Proposal) (Outcome, error) {
	slug, err := decodePostTypeSlug(proposal.Arguments)
	if err != nil {
		return Outcome{}, err
	}
	if err := t.port.Delete(ctx, slug); err != nil {
		return Outcome{}, err
	}
	return Outcome{
		Label:  "Post type " + slug + " deleted",
		Result: marshalChanges(map[string]any{"postType": slug, "slug": slug}),
	}, nil
}

// Undo refuses: a deleted definition is gone, fields and all.
func (t *postTypeDeleteTool) Undo(_ context.Context, _ assistantdomain.Actor, _ assistantdomain.Proposal) (Outcome, error) {
	return Outcome{}, invalidf("a deleted post type cannot be restored")
}
