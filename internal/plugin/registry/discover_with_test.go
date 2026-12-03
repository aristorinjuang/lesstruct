package registry_test

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/loader"
	"github.com/aristorinjuang/lesstruct/internal/plugin/registry"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
	"time"
)

func TestDiscoverHooksWith(t *testing.T) {
	tests := []struct {
		name        string
		opts        registry.HookOptions
		wantErr     bool
	}{
		{
			name: "success - custom priority and LogAndContinue",
			opts: registry.HookOptions{
				FailureMode: plugin.LogAndContinue,
				Priority:    5,
			},
			wantErr: false,
		},
		{
			name: "success - default options",
			opts: registry.HookOptions{
				FailureMode: plugin.DefaultFailureMode,
				Priority:    plugin.DefaultPriority,
			},
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			rt, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{})
			require.NoError(t, err)
			t.Cleanup(func() { _ = rt.Close(ctx) })

			compiled, err := rt.Runtime().CompileModule(ctx, hookSaveWasm)
			require.NoError(t, err)

			mod, err := rt.Runtime().InstantiateModule(
				ctx,
				compiled,
				wazero.NewModuleConfig().WithName("with-opts"),
			)
			require.NoError(t, err)

			plg := loader.LoadedPlugin{
				Plugin: plugin.Plugin{
					Name:     "with-opts",
					Status:   plugin.StatusLoaded,
					LoadedAt: time.Now(),
				},
				Module: mod,
			}

			reg := registry.NewRegistry(nil)
			err = registry.DiscoverHooksWith(ctx, plg, reg, rt, tt.opts, func(string) {})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			hooks := reg.Hooks()
			require.Len(t, hooks[plugin.HookBeforeSave], 1)
			assert.Equal(t, tt.opts.Priority, hooks[plugin.HookBeforeSave][0].Priority)
			assert.Equal(t, tt.opts.FailureMode, hooks[plugin.HookBeforeSave][0].FailureMode)
		})
	}
}
