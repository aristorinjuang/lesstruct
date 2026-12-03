package bootstrap

import (
	"context"
	"fmt"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/devmode"
	"github.com/aristorinjuang/lesstruct/internal/plugin/hostfunctions"
	"github.com/aristorinjuang/lesstruct/internal/plugin/loader"
	"github.com/aristorinjuang/lesstruct/internal/plugin/registry"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
)

func effectiveMaxMemoryBytes(
	rtConfig runtime.RuntimeConfig,
	manifest *capability.Manifest,
) uint64 {
	base := rtConfig.MaxMemoryBytes
	if base == 0 {
		base = runtime.DefaultMaxMemory
	}
	if manifest == nil || manifest.MaxMemoryMB <= 0 {
		return base
	}
	manifestBytes := uint64(manifest.MaxMemoryMB) * 1024 * 1024
	if manifestBytes < base {
		return manifestBytes
	}
	return base
}

type PluginSource struct {
	Name     string
	Wasm     []byte
	Manifest *capability.Manifest
}

type HostConfig struct {
	HTTPClient *http.Client
	DB         hostfunctions.DBExecutor
}

type HookOptions struct {
	FailureMode plugin.FailureMode
	Priority    int
}

type PluginSystem struct {
	runtimes  []runtime.Runtime
	loaders   []loader.Loader
	registry  *registry.Registry
	hostFuncs *hostfunctions.Registry
	watcher   *devmode.Watcher
	plugins   []loader.LoadedPlugin
	logger    func(string)
	closeOnce sync.Once
}

func (ps *PluginSystem) Close(ctx context.Context) error {
	var err error
	ps.closeOnce.Do(func() {
		if ps.watcher != nil {
			ps.watcher.Stop()
		}

		for i := range ps.plugins {
			plg := &ps.plugins[i]
			ps.registry.Unregister(plg.Name)
			if len(ps.loaders) > 0 {
				idx := i
				if idx >= len(ps.loaders) {
					idx = 0
				}
				if unloadErr := ps.loaders[idx].Unload(ctx, plg); unloadErr != nil {
					ps.logger(fmt.Sprintf("Failed to unload plugin: %s: %v", plg.Name, unloadErr))
				}
			}
		}

		if ps.hostFuncs != nil {
			_ = ps.hostFuncs.Close()
		}

		for _, rt := range ps.runtimes {
			if closeErr := rt.Close(ctx); closeErr != nil {
				err = closeErr
			}
		}
	})
	return err
}

func (ps *PluginSystem) Registry() *registry.Registry {
	return ps.registry
}

// Plugins returns the loaded plugins' metadata; the live WASM handles stay
// inside the plugin runtime.
func (ps *PluginSystem) Plugins() []plugin.Plugin {
	plugins := make([]plugin.Plugin, len(ps.plugins))
	for i := range ps.plugins {
		plugins[i] = ps.plugins[i].Plugin
	}
	return plugins
}

func NewPluginSystemFromSources(
	ctx context.Context,
	rtConfig runtime.RuntimeConfig,
	hostConfig HostConfig,
	sources []PluginSource,
	hookOpts HookOptions,
	logger func(string),
) (*PluginSystem, error) {
	if logger == nil {
		logger = func(string) {}
	}
	if rtConfig.Logger == nil {
		rtConfig.Logger = logger
	}

	reg := registry.NewRegistry(logger)
	hostFuncs := hostfunctions.NewRegistry(hostConfig.HTTPClient, hostConfig.DB, logger)

	var (
		runtimes []runtime.Runtime
		loaders  []loader.Loader
		plugins  []loader.LoadedPlugin
	)

	for _, src := range sources {
		if src.Manifest != nil {
			if err := src.Manifest.Validate(); err != nil {
				for _, prev := range runtimes {
					_ = prev.Close(ctx)
				}
				return nil, fmt.Errorf("invalid manifest for %s: %w", src.Name, err)
			}
		}
		cfg := rtConfig
		cfg.Logger = logger
		cfg.MaxMemoryBytes = effectiveMaxMemoryBytes(rtConfig, src.Manifest)
		rt, err := runtime.NewRuntime(ctx, cfg)
		if err != nil {
			for _, prev := range runtimes {
				_ = prev.Close(ctx)
			}
			return nil, fmt.Errorf("creating runtime for %s: %w", src.Name, err)
		}

		ldr := loader.NewLoader(rt, "", hostFuncs, logger)
		plg, err := ldr.LoadBytes(ctx, src.Name, src.Wasm, src.Manifest)
		if err != nil {
			logger(fmt.Sprintf("Failed to load plugin: %s - %v", src.Name, err))
			_ = rt.Close(ctx)
			continue
		}

		regOpts := registry.HookOptions{
			FailureMode: hookOpts.FailureMode,
			Priority:    hookOpts.Priority,
		}
		if err := registry.DiscoverHooksWith(ctx, plg, reg, rt, regOpts, logger); err != nil {
			logger(fmt.Sprintf("Failed to discover hooks for plugin %s: %v", plg.Name, err))
			_ = ldr.Unload(ctx, &plg)
			_ = rt.Close(ctx)
			continue
		}

		runtimes = append(runtimes, rt)
		loaders = append(loaders, ldr)
		plugins = append(plugins, plg)
		logger(fmt.Sprintf("Loaded plugin: %s", src.Name))
	}

	return &PluginSystem{
		runtimes:  runtimes,
		loaders:   loaders,
		registry:  reg,
		hostFuncs: hostFuncs,
		plugins:   plugins,
		logger:    logger,
	}, nil
}

func NewPluginSystem(
	ctx context.Context,
	pluginsDir string,
	devMode bool,
	hostFuncs *hostfunctions.Registry,
	logger func(string),
) (*PluginSystem, error) {
	if logger == nil {
		logger = func(string) {}
	}

	if devMode {
		rt, err := runtime.NewRuntime(ctx, runtime.RuntimeConfig{Logger: logger})
		if err != nil {
			return nil, fmt.Errorf("creating runtime: %w", err)
		}

		ldr := loader.NewLoader(rt, pluginsDir, hostFuncs, logger)

		if err := ldr.EnsurePluginsDir(); err != nil {
			_ = rt.Close(ctx)
			return nil, fmt.Errorf("ensuring plugins directory: %w", err)
		}

		reg := registry.NewRegistry(logger)

		loadedPlugins, results := ldr.LoadAll(ctx)

		for _, r := range results {
			if r.Err != nil {
				logger(fmt.Sprintf("Failed to load plugin: %v", r.Err))
			}
		}

		for i := range loadedPlugins {
			plg := loadedPlugins[i]
			if err := registry.DiscoverHooks(ctx, plg, reg, rt, logger); err != nil {
				logger(fmt.Sprintf("Failed to discover hooks for plugin %s: %v", plg.Name, err))
			}
		}

		w := devmode.NewWatcher(ldr, reg, rt, pluginsDir, logger)
		if err := w.Start(ctx); err != nil {
			logger("Failed to start development mode watcher: " + err.Error())
		}

		return &PluginSystem{
			runtimes:  []runtime.Runtime{rt},
			loaders:   []loader.Loader{ldr},
			registry:  reg,
			hostFuncs: hostFuncs,
			watcher:   w,
			plugins:   loadedPlugins,
			logger:    logger,
		}, nil
	}

	if err := os.MkdirAll(pluginsDir, 0o755); err != nil {
		return nil, fmt.Errorf("ensuring plugins directory: %w", err)
	}

	entries, err := os.ReadDir(pluginsDir)
	if err != nil {
		return nil, fmt.Errorf("reading plugins directory: %w", err)
	}

	reg := registry.NewRegistry(logger)
	baseConfig := runtime.RuntimeConfig{Logger: logger}

	var (
		runtimes []runtime.Runtime
		loaders  []loader.Loader
		plugins  []loader.LoadedPlugin
	)

	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".wasm") {
			continue
		}
		filePath := filepath.Join(pluginsDir, entry.Name())
		manifestPath := strings.TrimSuffix(filePath, ".wasm") + ".manifest"
		manifest, err := capability.LoadManifest(manifestPath)
		if err != nil {
			logger(fmt.Sprintf("Failed to load plugin: %s - %v", entry.Name(), err))
			continue
		}

		cfg := baseConfig
		cfg.Logger = logger
		cfg.MaxMemoryBytes = effectiveMaxMemoryBytes(baseConfig, manifest)
		rt, err := runtime.NewRuntime(ctx, cfg)
		if err != nil {
			logger(fmt.Sprintf("Failed to load plugin: %s - %v", entry.Name(), err))
			continue
		}

		ldr := loader.NewLoader(rt, pluginsDir, hostFuncs, logger)
		plg, _, err := ldr.Load(ctx, filePath)
		if err != nil {
			logger(fmt.Sprintf("Failed to load plugin: %s - %v", entry.Name(), err))
			_ = rt.Close(ctx)
			continue
		}

		if err := registry.DiscoverHooks(ctx, plg, reg, rt, logger); err != nil {
			logger(fmt.Sprintf("Failed to discover hooks for plugin %s: %v", plg.Name, err))
			_ = ldr.Unload(ctx, &plg)
			_ = rt.Close(ctx)
			continue
		}

		runtimes = append(runtimes, rt)
		loaders = append(loaders, ldr)
		plugins = append(plugins, plg)
		logger(fmt.Sprintf("Loaded plugin: %s", entry.Name()))
	}

	if len(plugins) > 1 {
		logger(fmt.Sprintf("Loaded %d plugins (cross-platform WASM)", len(plugins)))
	} else if len(plugins) == 1 {
		logger("Loaded plugin: cross-platform WASM compatible")
	}
	logger("Production mode activated - startup-load enabled")

	return &PluginSystem{
		runtimes:  runtimes,
		loaders:   loaders,
		registry:  reg,
		hostFuncs: hostFuncs,
		plugins:   plugins,
		logger:    logger,
	}, nil
}
