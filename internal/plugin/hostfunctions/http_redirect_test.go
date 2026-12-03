package hostfunctions

import (
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestClientForManifestRedirect(t *testing.T) {
	tests := []struct {
		name          string
		allowRedirect bool
		wantErr       bool
	}{
		{
			name:          "success - redirect to allowed host follows",
			allowRedirect: true,
			wantErr:       false,
		},
		{
			name:          "success - redirect to disallowed host blocked",
			allowRedirect: false,
			wantErr:       true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var secondHit bool
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				secondHit = true
				_, _ = w.Write([]byte("second"))
			}))
			t.Cleanup(second.Close)

			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, second.URL+"/target", http.StatusFound)
			}))
			t.Cleanup(first.Close)

			manifest := &capability.Manifest{
				Name:    "redirect-test",
				Version: "1.0.0",
				Capabilities: capability.Capabilities{
					HTTP: []string{first.URL + "/*"},
				},
			}
			if tt.allowRedirect {
				manifest.Capabilities.HTTP = append(manifest.Capabilities.HTTP, second.URL+"/*")
			}

			client := clientForManifest(nil, manifest, func(string) {})
			require.NotNil(t, client)

			resp, err := client.Get(first.URL)
			if tt.wantErr {
				require.Error(t, err)
				assert.False(t, secondHit)
				return
			}
			require.NoError(t, err)
			_ = resp.Body.Close()
			assert.True(t, secondHit)
		})
	}
}

func TestNewRegistrySafeDefaultClient(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - nil client gets safe default",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := NewRegistry(nil, nil, nil)
			require.NotNil(t, r)
			if tt.wantErr {
				return
			}
			assert.NotEqual(t, http.DefaultClient, r.httpClient)
			assert.Equal(t, "10s", r.httpClient.Timeout.String())
			_ = r.Close()
		})
	}
}
