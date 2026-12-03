package loader

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/hostfunctions"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/tetratelabs/wazero"
)

// failedPlugin returns the failure record for a load that never instantiated.
func failedPlugin() LoadedPlugin {
	return LoadedPlugin{Plugin: plugin.Plugin{Status: plugin.StatusFailed}}
}

// importsHostModule reports whether the compiled guest declares an import
// from the lesstruct host module (a capability function such as
// log_info). Such a guest only instantiates once the loader provides the
// host module from the plugin's capability manifest.
func importsHostModule(compiled wazero.CompiledModule) bool {
	for _, fn := range compiled.ImportedFunctions() {
		// Imported functions carry their module/name on Import, not on
		// the ModuleName/Name accessors (those describe exports).
		if moduleName, _, isImport := fn.Import(); isImport && moduleName == hostfunctions.HostModuleName {
			return true
		}
	}
	return false
}

type Loader struct {
	rt            runtime.Runtime
	pluginsDir    string
	hostFunctions *hostfunctions.Registry
	logger        func(string)
}

func (l Loader) Discover(ctx context.Context) ([]string, error) {
	entries, err := os.ReadDir(l.pluginsDir)
	if err != nil {
		return nil, fmt.Errorf("reading plugins directory: %w", err)
	}

	var paths []string
	for _, entry := range entries {
		if entry.IsDir() || !strings.HasSuffix(entry.Name(), ".wasm") {
			continue
		}
		paths = append(paths, filepath.Join(l.pluginsDir, entry.Name()))
	}

	return paths, nil
}

// Load loads a single .wasm plugin, along with its optional capability
// manifest. The returned LoadedPlugin pairs the domain metadata with the live
// WASM instance; the manifest is nil when the plugin has none.
func (l Loader) Load(
	ctx context.Context,
	filePath string,
) (LoadedPlugin, *capability.Manifest, error) {
	wasmBytes, err := os.ReadFile(filePath)
	if err != nil {
		return failedPlugin(), nil, fmt.Errorf(
			"reading %s: %w",
			filePath,
			err,
		)
	}

	pluginName := strings.TrimSuffix(filepath.Base(filePath), ".wasm")

	// Load capability manifest if present
	manifestPath := strings.TrimSuffix(filePath, ".wasm") + ".manifest"
	manifest, manifestErr := capability.LoadManifest(manifestPath)
	if manifestErr != nil {
		return failedPlugin(), nil, fmt.Errorf(
			"loading manifest %s: %w",
			manifestPath,
			manifestErr,
		)
	}

	plg, err := l.loadCompiled(ctx, pluginName, filePath, wasmBytes, manifest, manifestPath)
	if err != nil {
		return failedPlugin(), manifest, err
	}

	return plg, manifest, nil
}

// LoadBytes loads a plugin from in-memory bytes with an already-parsed
// manifest. FilePath is empty for bytes-loaded plugins.
func (l Loader) LoadBytes(
	ctx context.Context,
	name string,
	wasmBytes []byte,
	manifest *capability.Manifest,
) (LoadedPlugin, error) {
	plg, err := l.loadCompiled(ctx, name, "", wasmBytes, manifest, "")
	if err != nil {
		return failedPlugin(), err
	}

	return plg, nil
}

func (l Loader) loadCompiled(
	ctx context.Context,
	pluginName string,
	filePath string,
	wasmBytes []byte,
	manifest *capability.Manifest,
	manifestPath string,
) (LoadedPlugin, error) {
	if manifest != nil {
		if err := manifest.Validate(); err != nil {
			return failedPlugin(), fmt.Errorf(
				"validating manifest for %s: %w",
				pluginName,
				err,
			)
		}
	}
	compiled, err := l.rt.Runtime().CompileModule(ctx, wasmBytes)
	if err != nil {
		return failedPlugin(), fmt.Errorf(
			"%w: %v",
			plugin.ErrPluginInvalidFormat,
			err,
		)
	}

	// If manifest exists, instantiate host functions before the plugin module
	if manifest != nil && l.hostFunctions != nil {
		if _, err := l.hostFunctions.InstantiateModule(ctx, l.rt.Runtime(), manifest); err != nil {
			_ = compiled.Close(ctx)
			return failedPlugin(), fmt.Errorf(
				"instantiating host functions for %s: %w",
				pluginName,
				err,
			)
		}
		l.logger(fmt.Sprintf(
			"Capability manifest loaded for %s (http=%v, db=%v)",
			pluginName,
			manifest.HasHTTP(),
			manifest.HasDatabase(),
		))
	}

	mod, err := l.rt.Runtime().InstantiateModule(
		ctx,
		compiled,
		wazero.NewModuleConfig().
			WithName(pluginName).
			WithStartFunctions(),
	)
	if err != nil {
		// A guest that imports host functions without a manifest sidecar
		// fails here with the raw wazero "module[lesstruct] not
		// instantiated" line. Name the missing file and the fix instead:
		// the usual cause is a manually copied .wasm whose .manifest
		// was left behind.
		if manifest == nil && importsHostModule(compiled) {
			_ = compiled.Close(ctx)
			if manifestPath == "" {
				return failedPlugin(), fmt.Errorf(
					"%w: %s imports host functions but no manifest was provided — provide the capability manifest",
					plugin.ErrPluginLoadFailed,
					pluginName,
				)
			}
			return failedPlugin(), fmt.Errorf(
				"%w: %s imports host functions but %s is missing — install via Build, or author the capability manifest",
				plugin.ErrPluginLoadFailed,
				pluginName,
				manifestPath,
			)
		}
		_ = compiled.Close(ctx)
		return failedPlugin(), fmt.Errorf(
			"%w: %v",
			plugin.ErrPluginLoadFailed,
			err,
		)
	}

	return LoadedPlugin{
		Plugin: plugin.Plugin{
			Name:     pluginName,
			FilePath: filePath,
			Status:   plugin.StatusLoaded,
			LoadedAt: time.Now(),
		},
		Module: mod,
	}, nil
}

func (l Loader) LoadAll(
	ctx context.Context,
) ([]LoadedPlugin, []PluginLoadResult) {
	var (
		loaded  []LoadedPlugin
		results []PluginLoadResult
	)

	paths, err := l.Discover(ctx)
	if err != nil {
		l.logger(fmt.Sprintf("Failed to discover plugins: %v", err))
		return nil, nil
	}

	for _, p := range paths {
		plg, manifest, loadErr := l.Load(ctx, p)
		result := PluginLoadResult{
			Plugin:   plg,
			Manifest: manifest,
			Err:      loadErr,
		}
		results = append(results, result)

		if loadErr != nil {
			l.logger(fmt.Sprintf("Failed to load plugin: %s - %v", filepath.Base(p), loadErr))
			continue
		}

		loaded = append(loaded, plg)
		l.logger(fmt.Sprintf("Loaded plugin: %s", filepath.Base(p)))
	}

	if len(loaded) > 1 {
		l.logger(fmt.Sprintf(
			"Loaded %d plugins (cross-platform WASM)",
			len(loaded),
		))
	} else if len(loaded) == 1 {
		l.logger("Loaded plugin: cross-platform WASM compatible")
	}

	return loaded, results
}

func (l Loader) Unload(ctx context.Context, plg *LoadedPlugin) error {
	if plg.Module == nil {
		return fmt.Errorf("cannot unload plugin %q: module is nil", plg.Name)
	}

	if err := plg.Module.Close(ctx); err != nil {
		return fmt.Errorf("closing plugin %q: %w", plg.Name, err)
	}

	plg.Status = plugin.StatusUnloaded
	return nil
}

func (l Loader) EnsurePluginsDir() error {
	if _, err := os.Stat(l.pluginsDir); err != nil {
		if err := os.MkdirAll(l.pluginsDir, 0o755); err != nil {
			return fmt.Errorf("creating plugins directory: %w", err)
		}
		l.logger("Created plugins/ directory")
	}

	return nil
}

func NewLoader(
	rt runtime.Runtime,
	pluginsDir string,
	hostFunctions *hostfunctions.Registry,
	logger func(string),
) Loader {
	if logger == nil {
		logger = func(string) {}
	}
	return Loader{
		rt:            rt,
		pluginsDir:    pluginsDir,
		hostFunctions: hostFunctions,
		logger:        logger,
	}
}
