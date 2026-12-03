package registry

import (
	"context"
	"fmt"
	"slices"
	"strings"
	"sync"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/loader"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
)

const wasmBaseOffset = 65536

func makeWasmHandler(
	plg loader.LoadedPlugin,
	funcName string,
	rt runtime.Runtime,
	mu *sync.Mutex,
) plugin.HookHandler {
	return func(ctx context.Context, data []byte) ([]byte, error) {
		mu.Lock()
		defer mu.Unlock()

		mem := plg.Module.Memory()
		if mem == nil {
			return nil, fmt.Errorf("plugin %q has no memory", plg.Name)
		}

		if !mem.Write(wasmBaseOffset, data) {
			return nil, fmt.Errorf("failed to write data to plugin %q memory", plg.Name)
		}

		dataLen := uint64(len(data))
		result := rt.ExecuteFunc(ctx, plg.Module, funcName, wasmBaseOffset, dataLen)
		if result.Err != nil {
			return nil, result.Err
		}

		if len(result.Results) == 0 {
			return nil, fmt.Errorf("plugin %q hook %q returned no results", plg.Name, funcName)
		}

		resultOffset := uint32(result.Results[0])
		if resultOffset == 0 {
			return nil, nil
		}

		resultLen := wasmResultLen(plg, rt, ctx, uint32(dataLen))

		resultData, ok := mem.Read(resultOffset, resultLen)
		if !ok {
			return nil, fmt.Errorf("failed to read result from plugin %q memory", plg.Name)
		}

		out := make([]byte, len(resultData))
		copy(out, resultData)

		return out, nil
	}
}

func wasmResultLen(
	plg loader.LoadedPlugin,
	rt runtime.Runtime,
	ctx context.Context,
	inputLen uint32,
) uint32 {
	fn := plg.Module.ExportedFunction("__hook_result_len")
	if fn == nil {
		return inputLen
	}

	result := rt.ExecuteFunc(ctx, plg.Module, "__hook_result_len", uint64(inputLen))
	if result.Err != nil || len(result.Results) == 0 {
		return inputLen
	}

	return uint32(result.Results[0])
}

type HookOptions struct {
	FailureMode plugin.FailureMode
	Priority    int
}

func DiscoverHooksWith(
	ctx context.Context,
	plg loader.LoadedPlugin,
	reg *Registry,
	rt runtime.Runtime,
	opts HookOptions,
	logger func(string),
) error {
	// One mutex per plugin instance: two concurrent hook calls on the same
	// guest share one linear memory buffer (fixed offset 65536), so they
	// must not interleave write, call and read. Calls queue behind a slow
	// hook for up to the execution limit.
	mu := &sync.Mutex{}
	exports := plg.Module.ExportedFunctionDefinitions()
	var discovered []string

	for name := range exports {
		if !strings.HasPrefix(name, "hook_") {
			continue
		}

		displayName := strings.TrimPrefix(name, "hook_")
		if displayName == "" {
			continue
		}

		canonicalName := plugin.ResolveWasmHookName(displayName)
		handler := makeWasmHandler(plg, name, rt, mu)

		if err := reg.Register(plugin.HookRegistration{
			PluginName:  plg.Name,
			HookName:    canonicalName,
			Priority:    opts.Priority,
			Handler:     handler,
			FailureMode: opts.FailureMode,
		}); err != nil {
			return fmt.Errorf("registering hook %q: %w", displayName, err)
		}

		discovered = append(discovered, displayName)
	}

	if len(discovered) > 0 {
		slices.Sort(discovered)
		logger(fmt.Sprintf(
			"Registered hooks: %s",
			strings.Join(discovered, ", "),
		))
	}

	return nil
}

func DiscoverHooks(
	ctx context.Context,
	plg loader.LoadedPlugin,
	reg *Registry,
	rt runtime.Runtime,
	logger func(string),
) error {
	return DiscoverHooksWith(
		ctx,
		plg,
		reg,
		rt,
		HookOptions{
			FailureMode: plugin.DefaultFailureMode,
			Priority:    plugin.DefaultPriority,
		},
		logger,
	)
}
