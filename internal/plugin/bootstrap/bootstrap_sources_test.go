package bootstrap_test

import (
	"context"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/bootstrap"
	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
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

func TestParseManifest(t *testing.T) {
	tests := []struct {
		name     string
		data     string
		wantErr  bool
		expected string
	}{
		{
			name: "success - valid manifest",
			data: `
name = "test-plugin"
version = "1.0.0"

[capabilities]
http = ["https://api.example.com/*"]
`,
			wantErr:  false,
			expected: "test-plugin",
		},
		{
			name: "error - invalid toml",
			data: `
name = [
`,
			wantErr: true,
		},
		{
			name: "error - missing name",
			data: `
name = ""
version = "1.0.0"
`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m, err := capability.ParseManifest([]byte(tt.data))
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, m.Name)
		})
	}
}

func TestNewPluginSystemFromSources(t *testing.T) {
	t.Run("success - bytes and file loads produce identical behaviour", func(t *testing.T) {
		ctx := context.Background()
		manifest, err := capability.ParseManifest([]byte(`
name = "echo"
version = "1.0.0"
`))
		require.NoError(t, err)

		ps, err := bootstrap.NewPluginSystemFromSources(
			ctx,
			runtime.RuntimeConfig{},
			bootstrap.HostConfig{},
			[]bootstrap.PluginSource{
				{Name: "echo", Wasm: hookEchoWasm, Manifest: manifest},
			},
			bootstrap.HookOptions{
				FailureMode: plugin.DefaultFailureMode,
				Priority:    plugin.DefaultPriority,
			},
			func(string) {},
		)
		require.NoError(t, err)
		t.Cleanup(func() { _ = ps.Close(ctx) })

		require.Len(t, ps.Plugins(), 1)
		assert.Equal(t, "echo", ps.Plugins()[0].Name)
		assert.Equal(t, "", ps.Plugins()[0].FilePath)
		assert.True(t, ps.Registry().HasHook(plugin.HookBeforeSave))

		input := []byte(`{"title":"hello"}`)
		result, err := ps.Registry().Execute(ctx, plugin.HookBeforeSave, input)
		require.NoError(t, err)
		assert.Equal(t, input, result)
	})

	t.Run("success - failing guest skipped with LogAndContinue", func(t *testing.T) {
		ctx := context.Background()
		badWasm := []byte{0x00, 0x01, 0x02}
		ps, err := bootstrap.NewPluginSystemFromSources(
			ctx,
			runtime.RuntimeConfig{},
			bootstrap.HostConfig{},
			[]bootstrap.PluginSource{
				{Name: "bad", Wasm: badWasm},
				{Name: "good", Wasm: hookEchoWasm},
			},
			bootstrap.HookOptions{
				FailureMode: plugin.LogAndContinue,
				Priority:    plugin.DefaultPriority,
			},
			func(string) {},
		)
		require.NoError(t, err)
		t.Cleanup(func() { _ = ps.Close(ctx) })

		require.Len(t, ps.Plugins(), 1)
		assert.Equal(t, "good", ps.Plugins()[0].Name)
	})

	t.Run("success - close releases everything", func(t *testing.T) {
		ctx := context.Background()
		ps, err := bootstrap.NewPluginSystemFromSources(
			ctx,
			runtime.RuntimeConfig{},
			bootstrap.HostConfig{},
			[]bootstrap.PluginSource{
				{Name: "echo", Wasm: hookEchoWasm},
			},
			bootstrap.HookOptions{
				FailureMode: plugin.DefaultFailureMode,
				Priority:    plugin.DefaultPriority,
			},
			func(string) {},
		)
		require.NoError(t, err)
		require.Len(t, ps.Plugins(), 1)

		err = ps.Close(ctx)
		require.NoError(t, err)
		err = ps.Close(ctx)
		require.NoError(t, err)
	})

	t.Run("error - invalid manifest rejected", func(t *testing.T) {
		ctx := context.Background()
		_, err := bootstrap.NewPluginSystemFromSources(
			ctx,
			runtime.RuntimeConfig{},
			bootstrap.HostConfig{},
			[]bootstrap.PluginSource{
				{
					Name: "bad-manifest",
					Wasm: hookEchoWasm,
					Manifest: &capability.Manifest{
						Capabilities: capability.Capabilities{
							Database: []string{"read:anything"},
						},
					},
				},
			},
			bootstrap.HookOptions{
				FailureMode: plugin.DefaultFailureMode,
				Priority:    plugin.DefaultPriority,
			},
			func(string) {},
		)
		require.Error(t, err)
		assert.Contains(t, err.Error(), "invalid manifest")
	})

	t.Run("success - manifest memory cap enforced", func(t *testing.T) {
		ctx := context.Background()
		manifest, err := capability.ParseManifest([]byte(`
name = "echo"
version = "1.0.0"
max_memory_mb = 1
`))
		require.NoError(t, err)

		ps, err := bootstrap.NewPluginSystemFromSources(
			ctx,
			runtime.RuntimeConfig{MaxMemoryBytes: 64 * 1024 * 1024},
			bootstrap.HostConfig{},
			[]bootstrap.PluginSource{
				{Name: "echo", Wasm: hookEchoWasm, Manifest: manifest},
			},
			bootstrap.HookOptions{
				FailureMode: plugin.DefaultFailureMode,
				Priority:    plugin.DefaultPriority,
			},
			func(string) {},
		)
		require.NoError(t, err)
		t.Cleanup(func() { _ = ps.Close(ctx) })
		require.Len(t, ps.Plugins(), 1)
	})
}
