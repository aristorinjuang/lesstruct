package mcpserver

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// postTypeFieldArgs carries one custom-field schema. Field types are
// text, textarea, number, date, datetime, email, url, select, checkbox,
// multiselect, list, and gallery; select and multiselect require
// options.
type postTypeFieldArgs struct {
	Name      string   `json:"name" jsonschema:"field label shown in the editor"`
	Slug      string   `json:"slug" jsonschema:"field key (lowercase snake_case, starts with a letter)"`
	Type      string   `json:"type" jsonschema:"text, textarea, number, date, datetime, email, url, select, checkbox, multiselect, list, or gallery"`
	Required  bool     `json:"required,omitempty" jsonschema:"whether new content must set the field"`
	Options   []string `json:"options,omitempty" jsonschema:"allowed values for select and multiselect fields"`
	Min       *float64 `json:"min,omitempty" jsonschema:"minimum for number fields"`
	Max       *float64 `json:"max,omitempty" jsonschema:"maximum for number fields"`
	MaxLength *int     `json:"maxLength,omitempty" jsonschema:"character cap for text, textarea, and list fields"`
	MaxItems  *int     `json:"maxItems,omitempty" jsonschema:"item cap for list and gallery fields"`
}

// postTypeCreateArgs carries the `post_type_create` payload. Every
// field maps one-to-one onto the POST /api/v1/post_types body.
type postTypeCreateArgs struct {
	Name          string              `json:"name" jsonschema:"post type name shown in the panel (required)"`
	Slug          string              `json:"slug" jsonschema:"post type slug: lowercase letters, numbers, hyphens, underscores (required)"`
	Description   string              `json:"description,omitempty" jsonschema:"one-line description (max 500 chars)"`
	NameID        string              `json:"name_id,omitempty" jsonschema:"optional Indonesian name override"`
	DescriptionID string              `json:"description_id,omitempty" jsonschema:"optional Indonesian description override"`
	Supports      []string            `json:"supports" jsonschema:"features the type supports: title, content, tags, featured_image, excerpt (at least one)"`
	Fields        []postTypeFieldArgs `json:"fields,omitempty" jsonschema:"typed custom fields (max 40 with system fields)"`
	SystemFields  []postTypeFieldArgs `json:"systemFields,omitempty" jsonschema:"system fields stored with content but hidden from the public editor"`
	Hidden        bool                `json:"hidden,omitempty" jsonschema:"hide the type from the panel list and public post-type endpoint"`
}

// postTypeUpdateArgs carries the `post_type_update` payload: the slug
// names the runtime type, the remaining fields replace its definition.
// The slug cannot change. Description, NameID, DescriptionID, Supports,
// and Hidden are pointers so an omitted key (nil) is told apart from an
// explicit empty/false: omitted values carry forward from the stored
// type, explicit ones replace it.
type postTypeUpdateArgs struct {
	Slug          string              `json:"slug" jsonschema:"slug of the runtime post type to replace"`
	Name          string              `json:"name" jsonschema:"post type name shown in the panel (required)"`
	Description   *string             `json:"description,omitempty" jsonschema:"one-line description (max 500 chars); omit to keep the stored value, send empty to clear it"`
	NameID        *string             `json:"name_id,omitempty" jsonschema:"optional Indonesian name override; omit to keep the stored value, send empty to clear it"`
	DescriptionID *string             `json:"description_id,omitempty" jsonschema:"optional Indonesian description override; omit to keep the stored value, send empty to clear it"`
	Supports      *[]string           `json:"supports,omitempty" jsonschema:"features the type supports: title, content, tags, featured_image, excerpt; omit to keep the stored value, send at least one to replace it"`
	Fields        []postTypeFieldArgs `json:"fields,omitempty" jsonschema:"typed custom fields (max 40 with system fields); omit to keep the stored list, send explicitly (possibly empty) to replace it"`
	SystemFields  []postTypeFieldArgs `json:"systemFields,omitempty" jsonschema:"system fields stored with content but hidden from the public editor; omit to keep the stored list, send explicitly (possibly empty) to replace it"`
	Hidden        *bool               `json:"hidden,omitempty" jsonschema:"hide the type from the panel list and public post-type endpoint; omit to keep the stored value, send false to unhide"`
}

// currentPostType is the slice of a stored post type definition the
// update handler carries forward when the caller omits a field.
type currentPostType struct {
	Slug          string   `json:"slug"`
	Description   string   `json:"description"`
	NameID        string   `json:"name_id"`
	DescriptionID string   `json:"description_id"`
	Supports      []string `json:"supports"`
	Hidden        bool     `json:"hidden"`
}

// postTypeDeleteArgs carries the `post_type_delete` payload. Deletion
// is refused without confirm:true, mirroring the other destructive
// tools, and refused server-side while content of the type exists.
type postTypeDeleteArgs struct {
	Slug    string `json:"slug" jsonschema:"slug of the runtime post type to delete"`
	Confirm bool   `json:"confirm,omitempty" jsonschema:"required true: deletion removes the type and its fields"`
}

func postTypeFieldRequests(fields []postTypeFieldArgs) []client.PostTypeFieldRequest {
	// A nil list stays nil (the server keeps the stored fields on an
	// update that omits them); an explicit empty list stays empty.
	if fields == nil {
		return nil
	}
	out := make([]client.PostTypeFieldRequest, 0, len(fields))
	for _, field := range fields {
		out = append(out, client.PostTypeFieldRequest{
			Name:      field.Name,
			Slug:      field.Slug,
			Type:      field.Type,
			Required:  field.Required,
			Options:   field.Options,
			Min:       field.Min,
			Max:       field.Max,
			MaxLength: field.MaxLength,
			MaxItems:  field.MaxItems,
		})
	}
	return out
}

func postTypeRequest(
	name string,
	slug string,
	description string,
	nameID string,
	descriptionID string,
	supports []string,
	fields []postTypeFieldArgs,
	systemFields []postTypeFieldArgs,
	hidden bool,
) client.PostTypeRequest {
	return client.PostTypeRequest{
		Name:          name,
		Slug:          slug,
		Description:   description,
		NameID:        nameID,
		DescriptionID: descriptionID,
		Supports:      supports,
		Fields:        postTypeFieldRequests(fields),
		SystemFields:  postTypeFieldRequests(systemFields),
		Hidden:        hidden,
	}
}

// stringOr returns value when set, otherwise fallback.
func stringOr(value *string, fallback string) string {
	if value == nil {
		return fallback
	}
	return *value
}

// supportsOr returns value when set, otherwise fallback.
func supportsOr(value *[]string, fallback []string) []string {
	if value == nil {
		return fallback
	}
	return *value
}

// boolOr returns value when set, otherwise fallback.
func boolOr(value *bool, fallback bool) bool {
	if value == nil {
		return fallback
	}
	return *value
}

// fetchCurrentPostType reads the stored definition of slug through the
// post types list, so the update handler can carry omitted fields
// forward instead of wiping them.
func fetchCurrentPostType(ctx context.Context, c *client.Client, slug string) (currentPostType, error) {
	data, _, err := c.ListPostTypes(ctx)
	if err != nil {
		return currentPostType{}, err
	}
	var types []currentPostType
	if err := json.Unmarshal(data, &types); err != nil {
		return currentPostType{}, fmt.Errorf("reading current post type %q: %w", slug, err)
	}
	for _, current := range types {
		if current.Slug == slug {
			return current, nil
		}
	}
	return currentPostType{}, fmt.Errorf("post_type_not_found: post type %q not found", slug)
}

// registerPostTypeTools adds the runtime post type tools to ms. All
// three act immediately (no proposal step — an MCP caller is already
// an authorized agent) through the same admin-only API the panel uses;
// validation, caps, and the content guards are the server's.
func registerPostTypeTools(ms *mcp.Server, c *client.Client) {
	mcp.AddTool(ms, &mcp.Tool{
		Name:        "post_type_create",
		Description: "Create a runtime post type with typed fields (admin only). The type is usable at once, in the panel and the public post-type endpoint. Refused for reserved or existing slugs, invalid field schemas, or past the caps (30 custom types, 40 fields).",
	}, makePostTypeCreateHandler(c))
	mcp.AddTool(ms, &mcp.Tool{
		Name:        "post_type_update",
		Description: "Replace a runtime post type's definition (admin only). The slug cannot change; built-in, config, and module types are read-only. Removing a field or changing its type is refused while posts hold values in it. Send the full new definition. Omitted description, name_id, description_id, supports, and hidden keep the stored values (send an explicit empty string or false to clear or unhide), while omitted fields and systemFields keep the stored lists.",
	}, makePostTypeUpdateHandler(c))
	mcp.AddTool(ms, &mcp.Tool{
		Name:        "post_type_delete",
		Description: "Delete a runtime post type and its fields (admin only, requires confirm:true). Refused while posts of that type exist and for non-runtime types.",
	}, makePostTypeDeleteHandler(c))
}

// makePostTypeCreateHandler returns the `post_type_create` handler.
func makePostTypeCreateHandler(
	c *client.Client,
) func(context.Context, *mcp.CallToolRequest, postTypeCreateArgs) (*mcp.CallToolResult, any, error) {
	return func(
		ctx context.Context,
		_ *mcp.CallToolRequest,
		args postTypeCreateArgs,
	) (*mcp.CallToolResult, any, error) {
		if strings.TrimSpace(args.Slug) == "" {
			return toolError(fmt.Errorf("VALIDATION_ERROR: slug is required")), nil, nil
		}
		data, meta, err := c.CreatePostType(ctx, postTypeRequest(
			args.Name,
			args.Slug,
			args.Description,
			args.NameID,
			args.DescriptionID,
			args.Supports,
			args.Fields,
			args.SystemFields,
			args.Hidden,
		))
		if err != nil {
			return toolError(err), nil, nil
		}
		return toolResult(data, meta), nil, nil
	}
}

// makePostTypeUpdateHandler returns the `post_type_update` handler.
func makePostTypeUpdateHandler(
	c *client.Client,
) func(context.Context, *mcp.CallToolRequest, postTypeUpdateArgs) (*mcp.CallToolResult, any, error) {
	return func(
		ctx context.Context,
		_ *mcp.CallToolRequest,
		args postTypeUpdateArgs,
	) (*mcp.CallToolResult, any, error) {
		slug := strings.TrimSpace(args.Slug)
		if slug == "" {
			return toolError(fmt.Errorf("VALIDATION_ERROR: slug is required")), nil, nil
		}
		// An omitted description, name_id, description_id, supports,
		// or hidden carries the stored value forward; only an explicit
		// empty string or false clears it. The full-replacement PUT
		// would otherwise wipe metadata (and unhide the type) for a
		// caller that omits them while changing one field, and an
		// omitted supports would fail validation outright.
		var current currentPostType
		if args.Description == nil || args.NameID == nil || args.DescriptionID == nil || args.Supports == nil || args.Hidden == nil {
			var err error
			current, err = fetchCurrentPostType(ctx, c, slug)
			if err != nil {
				return toolError(err), nil, nil
			}
		}
		data, meta, err := c.UpdatePostType(ctx, slug, postTypeRequest(
			args.Name,
			slug,
			stringOr(args.Description, current.Description),
			stringOr(args.NameID, current.NameID),
			stringOr(args.DescriptionID, current.DescriptionID),
			supportsOr(args.Supports, current.Supports),
			args.Fields,
			args.SystemFields,
			boolOr(args.Hidden, current.Hidden),
		))
		if err != nil {
			return toolError(err), nil, nil
		}
		return toolResult(data, meta), nil, nil
	}
}

// makePostTypeDeleteHandler returns the `post_type_delete` handler.
func makePostTypeDeleteHandler(
	c *client.Client,
) func(context.Context, *mcp.CallToolRequest, postTypeDeleteArgs) (*mcp.CallToolResult, any, error) {
	return func(
		ctx context.Context,
		_ *mcp.CallToolRequest,
		args postTypeDeleteArgs,
	) (*mcp.CallToolResult, any, error) {
		slug := strings.TrimSpace(args.Slug)
		if slug == "" {
			return toolError(fmt.Errorf("VALIDATION_ERROR: slug is required")), nil, nil
		}
		if !args.Confirm {
			return toolError(fmt.Errorf("VALIDATION_ERROR: confirm:true is required for this destructive decision")), nil, nil
		}
		if _, _, err := c.DeletePostType(ctx, slug); err != nil {
			return toolError(err), nil, nil
		}
		return toolJSON(map[string]any{"deleted": true, "slug": slug}), nil, nil
	}
}
