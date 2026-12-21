package mcpserver_test

import (
	"net/http"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestPostTypeToolsCreate(t *testing.T) {
	createdBody := `{"data":{"name":"Recipe","slug":"recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"number","required":true}],"source":"runtime"}}`
	reservedBody := `{"error":{"code":"post_type_reserved","message":"post type \"admin\": post type slug is reserved"}}`

	tests := []struct {
		name       string
		args       map[string]any
		body       string
		status     int
		wantErr    bool
		wantText   []string
		wantMethod string
		wantPath   string
	}{
		{
			name: "success - creates through the API with fields",
			args: map[string]any{
				"name":     "Recipe",
				"slug":     "recipe",
				"supports": []any{"title", "content"},
				"fields": []any{
					map[string]any{"name": "Price", "slug": "price", "type": "number", "required": true},
				},
			},
			body:       createdBody,
			status:     http.StatusCreated,
			wantMethod: http.MethodPost,
			wantPath:   "/api/v1/post_types",
			wantText:   []string{`"slug":"recipe"`, `"source":"runtime"`},
		},
		{
			name: "error - reserved slug surfaces the API code",
			args: map[string]any{
				"name": "Admin", "slug": "admin", "supports": []any{"title"},
			},
			body:     reservedBody,
			status:   http.StatusUnprocessableEntity,
			wantErr:  true,
			wantText: []string{"post_type_reserved"},
		},
		{
			name:    "error - blank slug is refused before the call",
			args:    map[string]any{"name": "Recipe", "slug": "  ", "supports": []any{"title"}},
			body:    createdBody,
			status:  http.StatusCreated,
			wantErr: true,
			wantText: []string{
				"slug is required",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &backendHandler{body: tt.body, status: tt.status}
			csess := testSession(t, h)
			text, isErr := callTool(t, csess, "post_type_create", tt.args)
			assert.Equal(t, tt.wantErr, isErr)
			for _, want := range tt.wantText {
				assert.Contains(t, text, want)
			}
			if tt.wantMethod != "" {
				assert.Equal(t, tt.wantMethod, h.gotMethod)
				assert.Equal(t, tt.wantPath, h.gotPath)
			}
		})
	}
}

func TestPostTypeToolsUpdate(t *testing.T) {
	updatedBody := `{"data":{"name":"Recipe Box","slug":"recipe","supports":["title"],"source":"runtime"}}`
	readOnlyBody := `{"error":{"code":"post_type_read_only","message":"post type \"recipe\": post type is read-only"}}`
	currentBody := `{"data":[{"name":"Recipe","slug":"recipe","description":"Cooked things","name_id":"Resep","description_id":"Makanan yang dimasak","supports":["title","content"],"hidden":true,"source":"runtime"}]}`

	tests := []struct {
		name            string
		args            map[string]any
		body            string
		status          int
		wantErr         bool
		wantText        []string
		wantMethod      string
		wantPath        string
		wantFieldsEmpty bool
		getBody         string
		getStatus       int
		wantPayload     map[string]any
		wantAbsent      []string
	}{
		{
			name: "success - replaces the definition by slug path",
			args: map[string]any{
				"slug":     "recipe",
				"name":     "Recipe Box",
				"supports": []any{"title"},
			},
			body:       updatedBody,
			status:     http.StatusOK,
			wantMethod: http.MethodPut,
			wantPath:   "/api/v1/post_types/recipe",
			wantText:   []string{`"name":"Recipe Box"`},
			getBody:    currentBody,
			getStatus:  http.StatusOK,
			wantPayload: map[string]any{
				"description":    "Cooked things",
				"name_id":        "Resep",
				"description_id": "Makanan yang dimasak",
				"hidden":         true,
			},
		},
		{
			name: "success - rename without supports carries the stored supports forward",
			args: map[string]any{
				"slug": "recipe",
				"name": "Recipe Box",
			},
			body:       updatedBody,
			status:     http.StatusOK,
			wantMethod: http.MethodPut,
			wantPath:   "/api/v1/post_types/recipe",
			wantText:   []string{`"name":"Recipe Box"`},
			getBody:    currentBody,
			getStatus:  http.StatusOK,
			wantPayload: map[string]any{
				"supports": []any{"title", "content"},
			},
		},
		{
			name: "success - explicit empty fields stay an empty list on the wire",
			args: map[string]any{
				"slug":     "recipe",
				"name":     "Recipe Box",
				"supports": []any{"title"},
				"fields":   []any{},
			},
			body:            updatedBody,
			status:          http.StatusOK,
			wantMethod:      http.MethodPut,
			wantPath:        "/api/v1/post_types/recipe",
			wantText:        []string{`"name":"Recipe Box"`},
			wantFieldsEmpty: true,
			getBody:         currentBody,
			getStatus:       http.StatusOK,
		},
		{
			name: "success - padded slug is trimmed before the call",
			args: map[string]any{
				"slug":     " recipe ",
				"name":     "Recipe Box",
				"supports": []any{"title"},
			},
			body:       updatedBody,
			status:     http.StatusOK,
			wantMethod: http.MethodPut,
			wantPath:   "/api/v1/post_types/recipe",
			wantText:   []string{`"name":"Recipe Box"`},
			getBody:    currentBody,
			getStatus:  http.StatusOK,
		},
		{
			name: "success - explicit empty description and false hidden clear instead of carrying forward",
			args: map[string]any{
				"slug":        "recipe",
				"name":        "Recipe Box",
				"description": "",
				"hidden":      false,
				"supports":    []any{"title"},
			},
			body:       updatedBody,
			status:     http.StatusOK,
			wantMethod: http.MethodPut,
			wantPath:   "/api/v1/post_types/recipe",
			wantText:   []string{`"name":"Recipe Box"`},
			getBody:    currentBody,
			getStatus:  http.StatusOK,
			wantPayload: map[string]any{
				"name_id": "Resep",
			},
			wantAbsent: []string{"description", "hidden"},
		},
		{
			name: "error - read-only type surfaces the API code",
			args: map[string]any{
				"slug": "recipe", "name": "Recipe Box", "supports": []any{"title"},
			},
			body:      readOnlyBody,
			status:    http.StatusForbidden,
			wantErr:   true,
			wantText:  []string{"post_type_read_only"},
			getBody:   currentBody,
			getStatus: http.StatusOK,
		},
		{
			name: "error - type absent from the current list is refused before the update",
			args: map[string]any{
				"slug": "recipe", "name": "Recipe Box", "supports": []any{"title"},
			},
			body:       updatedBody,
			status:     http.StatusOK,
			wantErr:    true,
			wantText:   []string{"post_type_not_found"},
			wantMethod: http.MethodGet,
			wantPath:   "/api/v1/post_types",
			getBody:    `{"data":[{"name":"Other","slug":"other","supports":["title"]}]}`,
			getStatus:  http.StatusOK,
		},
		{
			name:    "error - blank slug is refused before the call",
			args:    map[string]any{"name": "Recipe", "slug": "", "supports": []any{"title"}},
			body:    updatedBody,
			status:  http.StatusOK,
			wantErr: true,
			wantText: []string{
				"slug is required",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &backendHandler{body: tt.body, status: tt.status}
			if tt.getBody != "" {
				h.bodies = map[string]struct {
					body   string
					status int
				}{
					"GET /api/v1/post_types":        {body: tt.getBody, status: tt.getStatus},
					"PUT /api/v1/post_types/recipe": {body: tt.body, status: tt.status},
				}
			}
			csess := testSession(t, h)
			text, isErr := callTool(t, csess, "post_type_update", tt.args)
			assert.Equal(t, tt.wantErr, isErr)
			for _, want := range tt.wantText {
				assert.Contains(t, text, want)
			}
			if tt.wantMethod != "" {
				assert.Equal(t, tt.wantMethod, h.gotMethod)
				assert.Equal(t, tt.wantPath, h.gotPath)
			}
			for key, want := range tt.wantPayload {
				assert.Equal(t, want, h.gotPayload[key], "payload field %s", key)
			}
			for _, key := range tt.wantAbsent {
				assert.NotContains(t, h.gotPayload, key)
			}
			if tt.wantFieldsEmpty {
				fields, ok := h.gotPayload["fields"].([]any)
				assert.True(t, ok, "fields must reach the API as an empty list, got %#v", h.gotPayload["fields"])
				assert.Empty(t, fields)
			}
		})
	}
}

func TestPostTypeToolsDelete(t *testing.T) {
	hasContentBody := `{"error":{"code":"post_type_has_content","message":"post type recipe still has 2 item(s)","details":{"slug":"recipe","count":2}}}`

	tests := []struct {
		name       string
		args       map[string]any
		body       string
		status     int
		wantErr    bool
		wantText   []string
		wantMethod string
		wantPath   string
	}{
		{
			name:       "success - deletes with confirm",
			args:       map[string]any{"slug": "recipe", "confirm": true},
			body:       ``,
			status:     http.StatusNoContent,
			wantMethod: http.MethodDelete,
			wantPath:   "/api/v1/post_types/recipe",
			wantText:   []string{`{"deleted":true,"slug":"recipe"}`},
		},
		{
			name:    "error - delete without confirm is refused before the call",
			args:    map[string]any{"slug": "recipe"},
			body:    ``,
			status:  http.StatusNoContent,
			wantErr: true,
			wantText: []string{
				"confirm:true is required",
			},
		},
		{
			name:    "error - type with content surfaces the API code",
			args:    map[string]any{"slug": "recipe", "confirm": true},
			body:    hasContentBody,
			status:  http.StatusConflict,
			wantErr: true,
			wantText: []string{
				"post_type_has_content",
			},
		},
		{
			name:    "error - blank slug is refused before the call",
			args:    map[string]any{"slug": " ", "confirm": true},
			body:    ``,
			status:  http.StatusNoContent,
			wantErr: true,
			wantText: []string{
				"slug is required",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &backendHandler{body: tt.body, status: tt.status}
			csess := testSession(t, h)
			text, isErr := callTool(t, csess, "post_type_delete", tt.args)
			assert.Equal(t, tt.wantErr, isErr)
			for _, want := range tt.wantText {
				assert.Contains(t, text, want)
			}
			if tt.wantMethod != "" {
				assert.Equal(t, tt.wantMethod, h.gotMethod)
				assert.Equal(t, tt.wantPath, h.gotPath)
			}
		})
	}
}
