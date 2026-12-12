package client_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	client "github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestGenerateMedia_JSONRequest(t *testing.T) {
	var gotPath, gotCT string
	var gotPayload map[string]any
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotCT = r.Header.Get("Content-Type")
		raw, _ := io.ReadAll(r.Body)
		gotPayload = map[string]any{}
		_ = json.Unmarshal(raw, &gotPayload)
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"media":{"id":77}},"error":null,"meta":{}}`))
	}))
	defer srv.Close()

	cl, err := client.New(srv.URL, "k")
	require.NoError(t, err)

	data, _, err := cl.GenerateMedia(context.Background(), client.GenerateMediaRequest{
		Prompt:            "A sunset",
		AspectRatio:       "16:9",
		ReferenceMediaIDs: []int{7},
	})
	require.NoError(t, err)
	assert.Contains(t, string(data), `"id":77`)
	assert.Equal(t, "/api/v1/media/generate", gotPath)
	assert.True(t, strings.HasPrefix(gotCT, "application/json"))
	assert.Equal(t, "A sunset", gotPayload["prompt"])
	assert.Equal(t, "16:9", gotPayload["aspectRatio"])
}

func TestGenerateMedia_MultipartReferences(t *testing.T) {
	var gotForm map[string]string
	var gotRef []byte
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotForm = map[string]string{}
		require.NoError(t, r.ParseMultipartForm(32<<20))
		for key, values := range r.MultipartForm.Value {
			if len(values) > 0 {
				gotForm[key] = values[0]
			}
		}
		if f, _, err := r.FormFile("references"); err == nil {
			gotRef, _ = io.ReadAll(f)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":{"media":{"id":78}},"error":null,"meta":{}}`))
	}))
	defer srv.Close()

	cl, err := client.New(srv.URL, "k")
	require.NoError(t, err)

	_, _, err = cl.GenerateMedia(context.Background(), client.GenerateMediaRequest{
		Prompt:            "A sunset in this style",
		Width:             800,
		Height:            400,
		ReferenceMediaIDs: []int{7},
		References: []client.GenerateMediaReference{
			{Filename: "style.png", Data: []byte("fake-png")},
		},
	})
	require.NoError(t, err)
	assert.Equal(t, "A sunset in this style", gotForm["prompt"])
	assert.Equal(t, "800", gotForm["width"])
	assert.Equal(t, "400", gotForm["height"])
	assert.Equal(t, "7", gotForm["referenceMediaIds"])
	assert.Equal(t, []byte("fake-png"), gotRef)
}

func TestGenerateMedia_Validation(t *testing.T) {
	cl, err := client.New("http://127.0.0.1:1", "k")
	require.NoError(t, err)

	tests := []struct {
		name string
		req  client.GenerateMediaRequest
	}{
		{
			name: "empty prompt",
			req:  client.GenerateMediaRequest{Prompt: "  "},
		},
		{
			name: "too many references",
			req: client.GenerateMediaRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{1, 2, 3, 4},
			},
		},
		{
			name: "oversized reference",
			req: client.GenerateMediaRequest{
				Prompt: "A sunset",
				References: []client.GenerateMediaReference{
					{Filename: "big.png", Data: make([]byte, (10<<20)+1)},
				},
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := cl.GenerateMedia(context.Background(), tt.req)
			require.Error(t, err)
			var apiErr *client.APIError
			require.ErrorAs(t, err, &apiErr)
			assert.Equal(t, "VALIDATION_ERROR", apiErr.Code)
		})
	}
}
