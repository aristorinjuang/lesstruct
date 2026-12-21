package client

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
)

// PostTypeFieldRequest is one custom-field schema in a post type write
// payload. It mirrors the server's field schema JSON exactly (the
// client hard-codes it; it cannot import the module's types).
type PostTypeFieldRequest struct {
	Name      string   `json:"name"`
	Slug      string   `json:"slug"`
	Type      string   `json:"type"`
	Required  bool     `json:"required,omitempty"`
	Options   []string `json:"options,omitempty"`
	Min       *float64 `json:"min,omitempty"`
	Max       *float64 `json:"max,omitempty"`
	MaxLength *int     `json:"maxLength,omitempty"`
	MaxItems  *int     `json:"maxItems,omitempty"`
}

// PostTypeRequest is the runtime post type write payload
// (name, slug, description, supports, typed fields). The server assigns
// the source; a caller-supplied one would be refused as unknown.
type PostTypeRequest struct {
	Name          string   `json:"name"`
	Slug          string   `json:"slug"`
	Description   string   `json:"description,omitempty"`
	NameID        string   `json:"name_id,omitempty"`
	DescriptionID string   `json:"description_id,omitempty"`
	Supports      []string `json:"supports"`
	// Fields and SystemFields carry no omitempty: nil marshals as null
	// (the server treats it as omitted and keeps the stored lists on
	// update), while an explicit empty list marshals as [] (removes them).
	Fields       []PostTypeFieldRequest `json:"fields"`
	SystemFields []PostTypeFieldRequest `json:"systemFields"`
	Hidden       bool                   `json:"hidden,omitempty"`
}

// ListPostTypes sends GET /api/v1/post_types and returns the decoded
// data (every registered post type, hidden ones included) and meta
// payloads, or an *APIError on failure.
func (c *Client) ListPostTypes(
	ctx context.Context,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/v1/post_types", nil, nil)
}

// CreatePostType sends POST /api/v1/post_types and returns the decoded
// data (the stored definition) and meta payloads, or an *APIError on
// failure (409 exists, 422 reserved/invalid, 404 runtime types off).
func (c *Client) CreatePostType(
	ctx context.Context,
	req PostTypeRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, "/api/v1/post_types", nil, req)
}

// UpdatePostType sends PUT /api/v1/post_types/{slug} and returns the
// decoded data (the stored definition) and meta payloads, or an
// *APIError on failure (403 read-only, 409 has-content, 422 invalid).
func (c *Client) UpdatePostType(
	ctx context.Context,
	slug string,
	req PostTypeRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v1/post_types/%s", url.PathEscape(slug)), nil, req)
}

// DeletePostType sends DELETE /api/v1/post_types/{slug}. A 204 No
// Content success returns (nil, nil, nil); failures return an *APIError
// (403 read-only, 404 unknown or runtime types off, 409 has-content).
func (c *Client) DeletePostType(
	ctx context.Context,
	slug string,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/post_types/%s", url.PathEscape(slug)), nil, nil)
}
