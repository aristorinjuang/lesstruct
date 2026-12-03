package registry_test

import (
	"fmt"
	"sync"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/loader"
	"github.com/aristorinjuang/lesstruct/internal/plugin/registry"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
)

func TestDiscoverHooksConcurrentCalls(t *testing.T) {
	tests := []struct {
		name        string
		concurrency int
		wantErr     bool
	}{
		{
			name:        "success - concurrent calls return matching outputs",
			concurrency: 20,
			wantErr:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := t.Context()
			rt, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{})
			require.NoError(t, err)
			t.Cleanup(func() { _ = rt.Close(ctx) })

			compiled, err := rt.Runtime().CompileModule(ctx, hookWithMemoryWasm)
			require.NoError(t, err)

			mod, err := rt.Runtime().InstantiateModule(
				ctx,
				compiled,
				wazero.NewModuleConfig().WithName("concurrent-plugin"),
			)
			require.NoError(t, err)

			plg := loader.LoadedPlugin{
				Plugin: plugin.Plugin{
					Name:   "concurrent-plugin",
					Status: plugin.StatusLoaded,
				},
				Module: mod,
			}

			reg := registry.NewRegistry(func(string) {})
			err = registry.DiscoverHooks(ctx, plg, reg, rt, func(string) {})
			require.NoError(t, err)

			var wg sync.WaitGroup
			errs := make([]error, tt.concurrency)
			results := make([][]byte, tt.concurrency)
			inputs := make([][]byte, tt.concurrency)
			for i := range tt.concurrency {
				inputs[i] = fmt.Appendf(nil, "payload-%03d-with-some-padding-data", i)
			}

			for i := range tt.concurrency {
				wg.Add(1)
				go func(idx int) {
					defer wg.Done()
					res, err := reg.Execute(ctx, plugin.HookBeforeSave, inputs[idx])
					errs[idx] = err
					results[idx] = res
				}(i)
			}
			wg.Wait()

			for i := range tt.concurrency {
				if tt.wantErr {
					require.Error(t, errs[i])
					return
				}
				require.NoError(t, errs[i])
				assert.Equal(t, inputs[i], results[i])
			}
		})
	}
}
