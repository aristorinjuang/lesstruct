package runtime

import (
	"context"
	"fmt"

	"github.com/tetratelabs/wazero"
	"github.com/tetratelabs/wazero/imports/wasi_snapshot_preview1"
)

func memoryLimitPages(maxMemoryBytes uint64) (uint32, error) {
	const pageSize = 65536
	pages := maxMemoryBytes / pageSize
	if pages == 0 {
		return 0, fmt.Errorf("max memory %d bytes is less than one page (%d bytes)", maxMemoryBytes, pageSize)
	}
	if pages > 65536 {
		return 0, fmt.Errorf("max memory %d bytes exceeds %d pages", maxMemoryBytes, 65536)
	}
	return uint32(pages), nil
}

type Runtime struct {
	runtime wazero.Runtime
	config  RuntimeConfig
}

func (r Runtime) Close(ctx context.Context) error {
	return r.runtime.Close(ctx)
}

func (r Runtime) Runtime() wazero.Runtime {
	return r.runtime
}

func (r Runtime) Config() RuntimeConfig {
	return r.config
}

func (r Runtime) GetVersion() string {
	return defaultWazeroVersion
}

func NewRuntime(ctx context.Context, config RuntimeConfig) (Runtime, error) {
	if config.MaxMemoryBytes == 0 {
		config.MaxMemoryBytes = DefaultMaxMemory
	}
	if config.MaxExecutionTime == 0 {
		config.MaxExecutionTime = DefaultMaxExecTime
	}
	if config.Logger == nil {
		config.Logger = func(string) {}
	}

	pages, err := memoryLimitPages(config.MaxMemoryBytes)
	if err != nil {
		return Runtime{}, err
	}

	engineConfig := wazero.NewRuntimeConfigCompiler().WithCloseOnContextDone(true).WithMemoryLimitPages(pages)
	if config.CompilationCache != nil {
		engineConfig = engineConfig.WithCompilationCache(config.CompilationCache)
	}

	r := wazero.NewRuntimeWithConfig(
		ctx,
		engineConfig,
	)

	if _, err := wasi_snapshot_preview1.Instantiate(ctx, r); err != nil {
		return Runtime{}, fmt.Errorf("instantiating WASI: %w", err)
	}

	config.Logger(fmt.Sprintf(
		"wazero runtime initialized successfully (version %s)",
		defaultWazeroVersion,
	))

	return Runtime{
		runtime: r,
		config:  config,
	}, nil
}
