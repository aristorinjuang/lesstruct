package pluginhost_test

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/pkg/pluginhost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// hookEchoWasm exports hook_before_save identity plus 2 pages of memory.
var hookEchoWasm = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x07, 0x01, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f,
	0x03, 0x02, 0x01, 0x00,
	0x05, 0x03, 0x01, 0x00, 0x02,
	0x07, 0x1d, 0x02,
	0x10, 0x68, 0x6f, 0x6f, 0x6b, 0x5f, 0x62, 0x65, 0x66, 0x6f, 0x72, 0x65, 0x5f, 0x73, 0x61, 0x76, 0x65, 0x00, 0x00,
	0x06, 0x6d, 0x65, 0x6d, 0x6f, 0x72, 0x79, 0x02, 0x00,
	0x0a, 0x06, 0x01, 0x04, 0x00, 0x20, 0x00, 0x0b,
}

// minDBWasm imports lesstruct.db_query and calls it with
// SELECT * FROM content_items, then echoes the input.
var minDBWasm = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x01, 0x0f, 0x02, 0x60, 0x04, 0x7f, 0x7f, 0x7f, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f, 0x02, 0x16, 0x01, 0x09, 0x6c, 0x65, 0x73, 0x73, 0x74, 0x72, 0x75, 0x63, 0x74, 0x08, 0x64, 0x62, 0x5f, 0x71, 0x75, 0x65, 0x72, 0x79, 0x00, 0x00, 0x03, 0x02, 0x01, 0x01, 0x05, 0x03, 0x01, 0x00, 0x02, 0x07, 0x1d, 0x02, 0x06, 0x6d, 0x65, 0x6d, 0x6f, 0x72, 0x79, 0x02, 0x00, 0x10, 0x68, 0x6f, 0x6f, 0x6b, 0x5f, 0x62, 0x65, 0x66, 0x6f, 0x72, 0x65, 0x5f, 0x73, 0x61, 0x76, 0x65, 0x00, 0x01, 0x0a, 0x12, 0x01, 0x10, 0x00, 0x41, 0x80, 0x08, 0x41, 0x1b, 0x41, 0x00, 0x41, 0x00, 0x10, 0x00, 0x1a, 0x20, 0x00, 0x0b, 0x0b, 0x22, 0x01, 0x00, 0x41, 0x80, 0x08, 0x0b, 0x1b, 0x53, 0x45, 0x4c, 0x45, 0x43, 0x54, 0x20, 0x2a, 0x20, 0x46, 0x52, 0x4f, 0x4d, 0x20, 0x63, 0x6f, 0x6e, 0x74, 0x65, 0x6e, 0x74, 0x5f, 0x69, 0x74, 0x65, 0x6d, 0x73,
}

// minHTTPWasm imports lesstruct.http_get and calls it with the hook input
// as URL, then echoes the input.
var minHTTPWasm = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x01, 0x0f, 0x02, 0x60, 0x04, 0x7f, 0x7f, 0x7f, 0x7f, 0x01, 0x7f, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f, 0x02, 0x16, 0x01, 0x09, 0x6c, 0x65, 0x73, 0x73, 0x74, 0x72, 0x75, 0x63, 0x74, 0x08, 0x68, 0x74, 0x74, 0x70, 0x5f, 0x67, 0x65, 0x74, 0x00, 0x00, 0x03, 0x02, 0x01, 0x01, 0x05, 0x03, 0x01, 0x00, 0x02, 0x07, 0x1d, 0x02, 0x06, 0x6d, 0x65, 0x6d, 0x6f, 0x72, 0x79, 0x02, 0x00, 0x10, 0x68, 0x6f, 0x6f, 0x6b, 0x5f, 0x62, 0x65, 0x66, 0x6f, 0x72, 0x65, 0x5f, 0x73, 0x61, 0x76, 0x65, 0x00, 0x01, 0x0a, 0x11, 0x01, 0x0f, 0x00, 0x20, 0x00, 0x20, 0x01, 0x41, 0x00, 0x41, 0x00, 0x10, 0x00, 0x1a, 0x20, 0x00, 0x0b,
}

// minInfiniteWasm exports hook_before_save as an infinite loop with memory.
var minInfiniteWasm = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00, 0x01, 0x07, 0x01, 0x60, 0x02, 0x7f, 0x7f, 0x01, 0x7f, 0x03, 0x02, 0x01, 0x00, 0x05, 0x03, 0x01, 0x00, 0x02, 0x07, 0x1d, 0x02, 0x10, 0x68, 0x6f, 0x6f, 0x6b, 0x5f, 0x62, 0x65, 0x66, 0x6f, 0x72, 0x65, 0x5f, 0x73, 0x61, 0x76, 0x65, 0x00, 0x00, 0x06, 0x6d, 0x65, 0x6d, 0x6f, 0x72, 0x79, 0x02, 0x00, 0x0a, 0x0a, 0x01, 0x08, 0x00, 0x03, 0x40, 0x0c, 0x00, 0x0b, 0x00, 0x0b,
}

type fakeDB struct {
	calls     int
	lastQuery string
}

func (f *fakeDB) QueryContext(
	ctx context.Context,
	query string,
	args ...any,
) (*sql.Rows, error) {
	f.calls++
	f.lastQuery = query
	return nil, sql.ErrNoRows
}

func (f *fakeDB) ExecContext(
	ctx context.Context,
	query string,
	args ...any,
) (sql.Result, error) {
	return nil, nil
}

func TestNewSystemHooksFire(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - echo hook returns input",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name: "echo",
						Wasm: hookEchoWasm,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sys.Close(ctx) })

			if tt.wantErr {
				return
			}

			payload, err := json.Marshal(pluginhost.HookData{
				ContentID: 0,
				UserID:    42,
				Title:     "hello",
				Content:   "world",
				Tags:      []string{"a"},
				Status:    "draft",
				PostType:  "post",
			})
			require.NoError(t, err)

			assert.True(t, sys.HasHook(pluginhost.HookBeforeSave))

			result, err := sys.Execute(ctx, pluginhost.HookBeforeSave, payload)
			require.NoError(t, err)
			assert.Equal(t, payload, result)

			infos := sys.Plugins()
			require.Len(t, infos, 1)
			assert.Equal(t, "echo", infos[0].Name)
		})
	}
}

func TestNewSystemDatabaseIsolated(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - db call reaches injected executor",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			fake := &fakeDB{}
			manifest, err := pluginhost.ParseManifest([]byte(
				"name = \"db\"\nversion = \"1.0.0\"\n[capabilities]\ndatabase = [\"read:content\"]\n",
			))
			require.NoError(t, err)

			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{},
				pluginhost.HostConfig{DB: fake},
				[]pluginhost.PluginSource{
					{
						Name:     "db",
						Wasm:     minDBWasm,
						Manifest: manifest,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sys.Close(ctx) })

			if tt.wantErr {
				return
			}

			_, err = sys.Execute(ctx, pluginhost.HookBeforeSave, []byte(`{"title":"hi"}`))
			require.NoError(t, err)
			assert.Equal(t, 1, fake.calls)
			assert.Equal(t, "SELECT * FROM content_items", fake.lastQuery)
		})
	}
}

func TestNewSystemHTTPRedirectBlocked(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - redirect to disallowed host blocked",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var secondHit bool
			second := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				secondHit = true
				_, _ = w.Write([]byte("second"))
			}))
			t.Cleanup(second.Close)

			first := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				http.Redirect(w, r, second.URL+"/target", http.StatusFound)
			}))
			t.Cleanup(first.Close)

			ctx := context.Background()
			manifest, err := pluginhost.ParseManifest(fmt.Appendf(
				nil,
				"name = \"http\"\nversion = \"1.0.0\"\n[capabilities]\nhttp = [\"%s/*\"]\n",
				first.URL,
			))
			require.NoError(t, err)

			client := &http.Client{Timeout: 10 * time.Second}
			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{},
				pluginhost.HostConfig{HTTPClient: client},
				[]pluginhost.PluginSource{
					{
						Name:     "http",
						Wasm:     minHTTPWasm,
						Manifest: manifest,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sys.Close(ctx) })

			if tt.wantErr {
				return
			}

			result, err := sys.Execute(ctx, pluginhost.HookBeforeSave, []byte(first.URL+"/"))
			require.NoError(t, err)
			assert.Equal(t, first.URL+"/", string(result))
			assert.False(t, secondHit)
		})
	}
}

func TestNewSystemTimeoutSurfaces(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - infinite hook times out",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{MaxExecutionTime: 100 * time.Millisecond},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name: "inf",
						Wasm: minInfiniteWasm,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sys.Close(ctx) })

			_, err = sys.Execute(ctx, pluginhost.HookBeforeSave, []byte("hi"))
			require.Error(t, err)
			if tt.wantErr {
				assert.True(
					t,
					errors.Is(err, pluginhost.ErrResourceLimitsExceeded) || errors.Is(err, pluginhost.ErrHookExecutionFailed),
				)
			}
		})
	}
}

func TestNewSystemMemoryErrorSurfaces(t *testing.T) {
	tests := []struct {
		name       string
		maxBytes   uint64
		wantErr    bool
		errContain string
	}{
		{
			name:       "error - less than one page",
			maxBytes:   1000,
			wantErr:    true,
			errContain: "less than one page",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			_, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{MaxMemoryBytes: tt.maxBytes},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name: "echo",
						Wasm: hookEchoWasm,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errContain != "" {
					assert.Contains(t, err.Error(), tt.errContain)
				}
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestSystemCloseFreesInstance(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - double close does not panic",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name: "echo",
						Wasm: hookEchoWasm,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)

			err = sys.Close(ctx)
			require.NoError(t, err)
			err = sys.Close(ctx)
			require.NoError(t, err)
			assert.False(t, sys.HasHook(pluginhost.HookBeforeSave))
			if tt.wantErr {
				return
			}
		})
	}
}

func TestHookDataJSONMatchesInternal(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - public and internal marshal identically",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			publicData := pluginhost.HookData{
				ContentID:    7,
				UserID:       42,
				Title:        "t",
				Content:      "c",
				Tags:         []string{"x"},
				Status:       "draft",
				PostType:     "post",
				CustomFields: map[string]any{"k": "v"},
			}
			internalData := plugin.HookData{
				ContentID:    7,
				UserID:       42,
				Title:        "t",
				Content:      "c",
				Tags:         []string{"x"},
				Status:       "draft",
				PostType:     "post",
				CustomFields: map[string]any{"k": "v"},
			}

			publicJSON, err := json.Marshal(publicData)
			require.NoError(t, err)
			internalJSON, err := json.Marshal(internalData)
			require.NoError(t, err)
			assert.Equal(t, string(internalJSON), string(publicJSON))
			assert.True(t, reflect.DeepEqual(publicJSON, internalJSON))

			if tt.wantErr {
				return
			}
		})
	}
}

func TestHookResultJSONMatchesInternal(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - public and internal marshal identically",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			title := "new-title"
			publicResult := pluginhost.HookResult{
				Title:        &title,
				CustomFields: map[string]any{"k": "v"},
			}
			internalResult := plugin.HookResult{
				Title:        &title,
				CustomFields: map[string]any{"k": "v"},
			}

			publicJSON, err := json.Marshal(publicResult)
			require.NoError(t, err)
			internalJSON, err := json.Marshal(internalResult)
			require.NoError(t, err)
			assert.Equal(t, string(internalJSON), string(publicJSON))
			assert.True(t, reflect.DeepEqual(publicJSON, internalJSON))

			emptyPublic, err := json.Marshal(pluginhost.HookResult{})
			require.NoError(t, err)
			emptyInternal, err := json.Marshal(plugin.HookResult{})
			require.NoError(t, err)
			assert.Equal(t, string(emptyInternal), string(emptyPublic))

			if tt.wantErr {
				return
			}
		})
	}
}

func TestNewSystemInvalidManifestRejected(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "error - invalid manifest rejected",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			_, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name: "bad",
						Wasm: hookEchoWasm,
						Manifest: &pluginhost.Manifest{
							Capabilities: pluginhost.Capabilities{
								Database: []string{"read:anything"},
							},
						},
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.Error(t, err)
			assert.Contains(t, err.Error(), "invalid manifest")
			if tt.wantErr {
				return
			}
		})
	}
}

func TestNewSystemManifestMemoryCapEnforced(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - manifest cap does not break small guest",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			manifest, err := pluginhost.ParseManifest([]byte(
				"name = \"echo\"\nversion = \"1.0.0\"\nmax_memory_mb = 1\n",
			))
			require.NoError(t, err)

			sys, err := pluginhost.NewSystem(
				ctx,
				pluginhost.RuntimeConfig{MaxMemoryBytes: 64 * 1024 * 1024},
				pluginhost.HostConfig{},
				[]pluginhost.PluginSource{
					{
						Name:     "echo",
						Wasm:     hookEchoWasm,
						Manifest: manifest,
					},
				},
				pluginhost.HookOptions{
					FailureMode: pluginhost.DefaultFailureMode,
					Priority:    pluginhost.DefaultPriority,
				},
			)
			require.NoError(t, err)
			t.Cleanup(func() { _ = sys.Close(ctx) })
			require.Len(t, sys.Plugins(), 1)

			if tt.wantErr {
				return
			}
		})
	}
}
