package cmd_test

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/aristorinjuang/lesstruct/cmd/lesstruct-cli/cmd"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// mediaGenerateServer records the generate request: JSON payload fields or
// multipart form values plus reference file bytes.
type mediaGenerateServer struct {
	gotPath     string
	gotCT       string
	gotPayload  map[string]any
	gotForm     map[string]string
	gotRefBytes []byte
	gotRefName  string
}

func (m *mediaGenerateServer) handler(status int, body string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		m.gotPath = r.URL.Path
		m.gotCT = r.Header.Get("Content-Type")
		if strings.HasPrefix(m.gotCT, "multipart/form-data") {
			m.gotForm = map[string]string{}
			if err := r.ParseMultipartForm(32 << 20); err == nil {
				for key, values := range r.MultipartForm.Value {
					if len(values) > 0 {
						m.gotForm[key] = values[0]
					}
				}
				if f, fh, err := r.FormFile("references"); err == nil {
					m.gotRefBytes, _ = io.ReadAll(f)
					m.gotRefName = fh.Filename
				}
			}
		} else {
			raw, _ := io.ReadAll(r.Body)
			m.gotPayload = map[string]any{}
			_ = json.Unmarshal(raw, &m.gotPayload)
		}
		w.Header().Set("Content-Type", "application/json")
		w.WriteHeader(status)
		_, _ = w.Write([]byte(body))
	})
}

func TestMediaGenerate_JSONRatio(t *testing.T) {
	rec := &mediaGenerateServer{}
	srv := httptest.NewServer(rec.handler(http.StatusOK, mediaSuccessBody))
	defer srv.Close()

	var out, errOut bytes.Buffer
	code := cmd.ExecuteArgs(
		[]string{
			"media", "generate",
			"--prompt", "A sunset over the ocean",
			"--ratio", "16:9",
			"--base-url", srv.URL,
			"--api-key", "k",
		},
		strings.NewReader(""),
		&out,
		&errOut,
	)

	assert.Equal(t, 0, code, "stderr: %s", errOut.String())
	assert.Equal(t, "/api/v1/media/generate", rec.gotPath)
	assert.Equal(t, "A sunset over the ocean", rec.gotPayload["prompt"])
	assert.Equal(t, "16:9", rec.gotPayload["aspectRatio"])
	assert.Contains(t, out.String(), "Generated media #5")
}

func TestMediaGenerate_MultipartReferenceAndCustomSize(t *testing.T) {
	dir := t.TempDir()
	refPath := filepath.Join(dir, "style.png")
	require.NoError(t, os.WriteFile(refPath, []byte("fake-png-bytes"), 0o644))

	rec := &mediaGenerateServer{}
	srv := httptest.NewServer(rec.handler(http.StatusOK, mediaSuccessBody))
	defer srv.Close()

	var out, errOut bytes.Buffer
	code := cmd.ExecuteArgs(
		[]string{
			"media", "generate",
			"--prompt", "A sunset in this style",
			"--size", "800x400",
			"--reference", refPath,
			"--reference-id", "7",
			"--base-url", srv.URL,
			"--api-key", "k",
		},
		strings.NewReader(""),
		&out,
		&errOut,
	)

	assert.Equal(t, 0, code, "stderr: %s", errOut.String())
	assert.Equal(t, "/api/v1/media/generate", rec.gotPath)
	assert.True(t, strings.HasPrefix(rec.gotCT, "multipart/form-data"), "content-type: %s", rec.gotCT)
	assert.Equal(t, "A sunset in this style", rec.gotForm["prompt"])
	assert.Equal(t, "800", rec.gotForm["width"])
	assert.Equal(t, "400", rec.gotForm["height"])
	assert.Equal(t, "7", rec.gotForm["referenceMediaIds"])
	assert.Equal(t, "style.png", rec.gotRefName)
	assert.Equal(t, []byte("fake-png-bytes"), rec.gotRefBytes)
}

func TestMediaGenerate_MutuallyExclusiveSizesRejected(t *testing.T) {
	args := []string{"media", "generate", "--prompt", "A sunset", "--ratio", "16:9", "--og"}
	var out, errOut bytes.Buffer
	code := cmd.ExecuteArgs(args, strings.NewReader(""), &out, &errOut)
	assert.NotEqual(t, 0, code)
	assert.Contains(t, fmt.Sprint(errOut.String(), out.String()), "only one of")
}

func TestMediaGenerate_MissingPromptRejected(t *testing.T) {
	var out, errOut bytes.Buffer
	code := cmd.ExecuteArgs([]string{"media", "generate"}, strings.NewReader(""), &out, &errOut)
	assert.NotEqual(t, 0, code)
	assert.Contains(t, fmt.Sprint(errOut.String(), out.String()), "--prompt is required")
}
