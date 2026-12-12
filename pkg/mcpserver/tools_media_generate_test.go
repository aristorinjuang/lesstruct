package mcpserver_test

import (
	"encoding/base64"
	"net/http"
	"strings"
	"testing"

	"github.com/stretchr/testify/assert"
)

func TestMediaTools_Generate(t *testing.T) {
	generatedBody := `{"data":{"media":{"id":77,"filename":"ai-generated.webp","originalFilename":"ai-generated.webp","mimeType":"image/webp","fileSize":1234,"altText":"A sunset","isWebp":true,"hash":"abc","url":"/uploads/media/ai-generated.webp","width":800,"height":450}}}`

	tests := []struct {
		name        string
		args        map[string]any
		body        string
		status      int
		wantErr     bool
		wantText    []string
		wantPayload map[string]any
		wantCT      string
	}{
		{
			name: "success - JSON with aspect ratio",
			args: map[string]any{
				"prompt":      "A sunset over the ocean",
				"aspectRatio": "16:9",
			},
			body:   generatedBody,
			status: http.StatusOK,
			wantText: []string{
				`"id":77`, `"width":800`,
			},
			wantPayload: map[string]any{
				"prompt":      "A sunset over the ocean",
				"aspectRatio": "16:9",
			},
		},
		{
			name: "success - multipart with base64 reference and media id",
			args: map[string]any{
				"prompt":            "A sunset in this style",
				"width":             800,
				"height":            400,
				"referenceMediaIds": []any{float64(7)},
				"references": []any{
					map[string]any{
						"filename":      "style.png",
						"contentBase64": base64.StdEncoding.EncodeToString([]byte("fake-png")),
					},
				},
			},
			body:    generatedBody,
			status:  http.StatusOK,
			wantErr: false,
			wantText: []string{
				`"id":77`,
			},
			wantCT: "multipart/form-data",
		},
		{
			name:    "error - missing prompt is refused",
			args:    map[string]any{"prompt": ""},
			body:    generatedBody,
			status:  http.StatusOK,
			wantErr: true,
			wantText: []string{
				"prompt is required",
			},
		},
		{
			name:    "error - not configured surfaces the server code",
			args:    map[string]any{"prompt": "A sunset"},
			body:    `{"error":{"code":"NOT_CONFIGURED","message":"AI image generation is not configured"}}`,
			status:  http.StatusServiceUnavailable,
			wantErr: true,
			wantText: []string{
				"NOT_CONFIGURED",
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &backendHandler{body: tt.body, status: tt.status}
			csess := testSession(t, h)
			text, isErr := callTool(t, csess, "media_generate", tt.args)
			assert.Equal(t, tt.wantErr, isErr)
			for _, want := range tt.wantText {
				assert.Contains(t, text, want)
			}
			if tt.wantPayload != nil {
				assert.Equal(t, http.MethodPost, h.gotMethod)
				assert.Equal(t, "/api/v1/media/generate", h.gotPath)
				for key, want := range tt.wantPayload {
					assert.Equal(t, want, h.gotPayload[key])
				}
			}
			if tt.wantCT != "" {
				assert.Equal(t, "/api/v1/media/generate", h.gotPath)
				assert.True(t, strings.HasPrefix(h.gotCT, tt.wantCT), "content-type: %s", h.gotCT)
			}
		})
	}
}
