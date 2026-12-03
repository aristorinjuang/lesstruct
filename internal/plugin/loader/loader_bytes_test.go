package loader_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/loader"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadBytes(t *testing.T) {
	tests := []struct {
		name     string
		wasm     []byte
		manifest string
		wantErr  bool
	}{
		{
			name:    "success - hooks only",
			wasm:    addWasm,
			wantErr: false,
		},
		{
			name: "success - with manifest",
			wasm: addWasm,
			manifest: `
name = "bytes-plugin"
version = "1.0.0"

[capabilities]
http = ["https://api.example.com/*"]
`,
			wantErr: false,
		},
		{
			name:    "error - invalid wasm",
			wasm:    []byte{0x00, 0x01},
			wantErr: true,
		},
		{
			name:    "error - invalid manifest rejected",
			wasm:    addWasm,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			rt, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{})
			require.NoError(t, err)
			t.Cleanup(func() { _ = rt.Close(ctx) })

			l := loader.NewLoader(rt, "", nil, func(string) {})

			var manifest *capability.Manifest
			if tt.manifest != "" {
				manifest, err = capability.ParseManifest([]byte(tt.manifest))
				require.NoError(t, err)
			}
			if tt.name == "error - invalid manifest rejected" {
				manifest = &capability.Manifest{
					Capabilities: capability.Capabilities{
						Database: []string{"read:anything"},
					},
				}
			}

			plg, err := l.LoadBytes(ctx, "bytes-plugin", tt.wasm, manifest)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "bytes-plugin", plg.Name)
			assert.Empty(t, plg.FilePath)
			assert.NotNil(t, plg.Module)
			t.Cleanup(func() { _ = l.Unload(ctx, &plg) })
		})
	}

	t.Run("success - bytes and file loads produce identical behaviour", func(t *testing.T) {
		dir := t.TempDir()
		pluginsDir := filepath.Join(dir, "plugins")
		require.NoError(t, os.MkdirAll(pluginsDir, 0o755))

		wasmPath := filepath.Join(pluginsDir, "identical.wasm")
		require.NoError(t, os.WriteFile(wasmPath, addWasm, 0o644))

		ctx := context.Background()
		rtFile, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = rtFile.Close(ctx) })

		rtBytes, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{})
		require.NoError(t, err)
		t.Cleanup(func() { _ = rtBytes.Close(ctx) })

		lFile := loader.NewLoader(rtFile, pluginsDir, nil, func(string) {})
		lBytes := loader.NewLoader(rtBytes, "", nil, func(string) {})

		filePlg, fileManifest, err := lFile.Load(ctx, wasmPath)
		require.NoError(t, err)
		assert.Nil(t, fileManifest)
		t.Cleanup(func() { _ = lFile.Unload(ctx, &filePlg) })

		bytesPlg, err := lBytes.LoadBytes(ctx, "identical", addWasm, nil)
		require.NoError(t, err)
		t.Cleanup(func() { _ = lBytes.Unload(ctx, &bytesPlg) })

		assert.Equal(t, filePlg.Name, bytesPlg.Name)
		assert.NotEmpty(t, filePlg.FilePath)
		assert.Empty(t, bytesPlg.FilePath)
		assert.NotNil(t, filePlg.Module)
		assert.NotNil(t, bytesPlg.Module)
	})
}
