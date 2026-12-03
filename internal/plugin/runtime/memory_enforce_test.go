package runtime_test

import (
	"context"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	"github.com/tetratelabs/wazero"
)

// growWasm exports "grow" as func (pages i32) -> i32 (previous size or -1)
// with one page of linear memory. memory.grow returns -1 on failure rather
// than trapping, so the test asserts on the return value.
var growWasm = []byte{
	0x00, 0x61, 0x73, 0x6d, 0x01, 0x00, 0x00, 0x00,
	0x01, 0x06, 0x01, 0x60, 0x01, 0x7f, 0x01, 0x7f,
	0x03, 0x02, 0x01, 0x00,
	0x05, 0x03, 0x01, 0x00, 0x01,
	0x07, 0x11, 0x02,
	0x06, 0x6d, 0x65, 0x6d, 0x6f, 0x72, 0x79, 0x02, 0x00,
	0x04, 0x67, 0x72, 0x6f, 0x77, 0x00, 0x00,
	0x0a, 0x08, 0x01, 0x06, 0x00, 0x20, 0x00, 0x40, 0x00, 0x0b,
}

func TestMemoryLimitEnforced(t *testing.T) {
	tests := []struct {
		name       string
		maxBytes   uint64
		growPages  uint64
		wantResult uint64
	}{
		{
			name:       "success - grow within small limit",
			maxBytes:   4 * 65536,
			growPages:  1,
			wantResult: 1,
		},
		{
			name:       "success - grow past small limit fails",
			maxBytes:   2 * 65536,
			growPages:  5,
			wantResult: 4294967295,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			rt, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{
				MaxMemoryBytes: tt.maxBytes,
			})
			require.NoError(t, err)
			t.Cleanup(func() { _ = rt.Close(ctx) })

			compiled, err := rt.Runtime().CompileModule(ctx, growWasm)
			require.NoError(t, err)

			mod, err := rt.Runtime().InstantiateModule(
				ctx,
				compiled,
				wazero.NewModuleConfig().WithName("grow-"+tt.name),
			)
			require.NoError(t, err)

			fn := mod.ExportedFunction("grow")
			require.NotNil(t, fn)

			results, err := fn.Call(ctx, tt.growPages)
			require.NoError(t, err)
			require.Len(t, results, 1)
			assert.Equal(t, tt.wantResult, results[0])
		})
	}
}
