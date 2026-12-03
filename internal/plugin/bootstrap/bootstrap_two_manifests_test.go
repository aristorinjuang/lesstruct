package bootstrap_test

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/bootstrap"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewPluginSystemTwoManifests(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - two manifest plugins load in production",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			dir := t.TempDir()
			pluginsDir := filepath.Join(dir, "plugins")
			require.NoError(t, os.MkdirAll(pluginsDir, 0o755))

			require.NoError(t, os.WriteFile(filepath.Join(pluginsDir, "a.wasm"), hookEchoWasm, 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(pluginsDir, "a.manifest"), []byte("name = \"a\"\nversion = \"1.0.0\"\n[capabilities]\nhttp = [\"https://a.example.com/*\"]\n"), 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(pluginsDir, "b.wasm"), hookEchoWasm, 0o644))
			require.NoError(t, os.WriteFile(filepath.Join(pluginsDir, "b.manifest"), []byte("name = \"b\"\nversion = \"1.0.0\"\n[capabilities]\nhttp = [\"https://b.example.com/*\"]\n"), 0o644))

			ps, err := bootstrap.NewPluginSystem(ctx, pluginsDir, false, nil, func(string) {})
			require.NoError(t, err)
			t.Cleanup(func() { _ = ps.Close(ctx) })

			if tt.wantErr {
				return
			}
			assert.Len(t, ps.Plugins(), 2)
		})
	}
}
