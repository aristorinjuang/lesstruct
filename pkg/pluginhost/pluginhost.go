// Package pluginhost embeds the Lesstruct WASM plugin host for use by
// programs that import Lesstruct as a library. A host builds a System from
// in-memory WASM bytes plus parsed manifests, scoped to one tenant, with
// its own database handle and HTTP client.
package pluginhost

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/BurntSushi/toml"
	"github.com/aristorinjuang/lesstruct/internal/domain/plugin"
	"github.com/aristorinjuang/lesstruct/internal/plugin/bootstrap"
	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/hostfunctions"
	plugruntime "github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/tetratelabs/wazero"
)

const (
	HookBeforeSave     HookName = "BeforeSaveContent"
	HookAfterPublish   HookName = "AfterPublishContent"
	HookBeforeDelete   HookName = "BeforeDeleteContent"
	HookAfterCreate    HookName = "AfterCreateContent"
	HookAfterUnpublish HookName = "AfterUnpublishContent"
	HookOnPluginLoaded HookName = "OnPluginLoaded"

	DefaultPriority = 100
)

const (
	FailFast FailureMode = iota
	LogAndContinue
	Fallback

	DefaultFailureMode = FailFast
)

var (
	ErrHookNotFound           = errors.New("pluginhost: hook not found")
	ErrHookExecutionFailed    = errors.New("pluginhost: hook execution failed")
	ErrResourceLimitsExceeded = errors.New("pluginhost: plugin exceeded resource limits")
	ErrPluginInvalidFormat    = errors.New("pluginhost: invalid WASM format")
	ErrPluginLoadFailed       = errors.New("pluginhost: plugin load failed")
)

func convertManifest(m *Manifest) *capability.Manifest {
	if m == nil {
		return nil
	}
	return &capability.Manifest{
		Name:        m.Name,
		Version:     m.Version,
		MaxMemoryMB: m.MaxMemoryMB,
		Capabilities: capability.Capabilities{
			HTTP:     append([]string{}, m.Capabilities.HTTP...),
			Database: append([]string{}, m.Capabilities.Database...),
			RateLimit: capability.RateLimitConfig{
				RequestsPerMinute: m.Capabilities.RateLimit.RequestsPerMinute,
			},
		},
	}
}

func convertRuntimeConfig(c RuntimeConfig) plugruntime.RuntimeConfig {
	return plugruntime.RuntimeConfig{
		MaxMemoryBytes:   c.MaxMemoryBytes,
		MaxExecutionTime: c.MaxExecutionTime,
		Logger:           c.Logger,
		CompilationCache: c.CompilationCache,
	}
}

func convertHookOptions(o HookOptions) bootstrap.HookOptions {
	return bootstrap.HookOptions{
		FailureMode: plugin.FailureMode(o.FailureMode),
		Priority:    o.Priority,
	}
}

func convertPluginSources(sources []PluginSource) []bootstrap.PluginSource {
	out := make([]bootstrap.PluginSource, 0, len(sources))
	for _, s := range sources {
		out = append(
			out,
			bootstrap.PluginSource{
				Name:     s.Name,
				Wasm:     s.Wasm,
				Manifest: convertManifest(s.Manifest),
			},
		)
	}
	return out
}

// RuntimeConfig controls per-tenant WASM execution limits.
type RuntimeConfig struct {
	MaxMemoryBytes   uint64
	MaxExecutionTime time.Duration
	Logger           func(string)
	CompilationCache wazero.CompilationCache
}

// HostConfig supplies per-tenant host resources.
type HostConfig struct {
	HTTPClient *http.Client
	DB         DBExecutor
}

// DBExecutor abstracts database access for host functions.
type DBExecutor interface {
	QueryContext(ctx context.Context, query string, args ...any) (*sql.Rows, error)
	ExecContext(ctx context.Context, query string, args ...any) (sql.Result, error)
}

// RateLimitConfig is reserved for future use. RequestsPerMinute is parsed
// for forward compatibility but no rate limiting is enforced today.
type RateLimitConfig struct {
	RequestsPerMinute int `toml:"requests_per_minute"`
}

// Capabilities mirrors the manifest capabilities section.
type Capabilities struct {
	HTTP      []string        `toml:"http"`
	Database  []string        `toml:"database"`
	RateLimit RateLimitConfig `toml:"rate_limit"`
}

// Manifest declares a plugin's capabilities. MaxMemoryMB caps the plugin's
// linear memory and is enforced per plugin as the minimum of the tenant
// runtime limit and the manifest value when positive.
type Manifest struct {
	Name         string       `toml:"name"`
	Version      string       `toml:"version"`
	MaxMemoryMB  int          `toml:"max_memory_mb"`
	Capabilities Capabilities `toml:"capabilities"`
}

// HasHTTP reports whether Manifest declares HTTP patterns.
func (m Manifest) HasHTTP() bool {
	return len(m.Capabilities.HTTP) > 0
}

// HasDatabase reports whether Manifest declares database permissions.
func (m Manifest) HasDatabase() bool {
	return len(m.Capabilities.Database) > 0
}

// Validate checks that Manifest has required fields and valid permissions.
func (m Manifest) Validate() error {
	return convertManifest(&m).Validate()
}

// IsHTTPURLAllowed checks whether url is covered by Manifest patterns.
func (m Manifest) IsHTTPURLAllowed(url string) bool {
	return convertManifest(&m).IsHTTPURLAllowed(url)
}

// HasDBPermission checks whether Manifest allows a specific db permission.
func (m Manifest) HasDBPermission(perm string) bool {
	return convertManifest(&m).HasDBPermission(perm)
}

// PluginSource is one in-memory plugin plus its parsed manifest.
type PluginSource struct {
	Name     string
	Wasm     []byte
	Manifest *Manifest
}

// HookOptions controls hook registration priority and failure handling.
type HookOptions struct {
	FailureMode FailureMode
	Priority    int
}

// FailureMode determines how hook failures are handled.
type FailureMode int

// String returns FailureMode as a human-readable string.
func (f FailureMode) String() string {
	return plugin.FailureMode(f).String()
}

// ParseFailureMode parses a failure mode string.
func ParseFailureMode(s string) FailureMode {
	return FailureMode(plugin.ParseFailureMode(s))
}

// HookName identifies a content lifecycle hook.
type HookName string

// String returns HookName as a string.
func (h HookName) String() string {
	return string(h)
}

// HookData is the JSON payload sent to and received from plugin hooks.
type HookData struct {
	ContentID    int            `json:"contentId"`
	UserID       int            `json:"userId"`
	Title        string         `json:"title"`
	Content      string         `json:"content"`
	Tags         []string       `json:"tags"`
	Status       string         `json:"status"`
	PostType     string         `json:"postType"`
	CustomFields map[string]any `json:"customFields,omitempty"`
}

// HookResult is the parse view of a before_save hook's returned JSON.
type HookResult struct {
	Title        *string        `json:"title"`
	CustomFields map[string]any `json:"customFields,omitempty"`
}

// PluginInfo describes a loaded plugin.
type PluginInfo struct {
	Name   string
	Status string
}

// System is a per-tenant plugin host built from in-memory sources.
type System struct {
	sys *bootstrap.PluginSystem
}

// Execute runs HookName with data through the registered chain.
func (s *System) Execute(
	ctx context.Context,
	hook HookName,
	data []byte,
) ([]byte, error) {
	if s.sys == nil {
		return nil, fmt.Errorf("pluginhost: system is closed")
	}
	result, err := s.sys.Registry().Execute(ctx, plugin.HookName(hook), data)
	if err != nil {
		if errors.Is(err, plugruntime.ErrResourceLimitsExceeded) {
			return nil, fmt.Errorf("%w: %w", ErrResourceLimitsExceeded, err)
		}
		if errors.Is(err, plugin.ErrHookNotFound) {
			return nil, fmt.Errorf("%w: %w", ErrHookNotFound, err)
		}
		return nil, fmt.Errorf("%w: %w", ErrHookExecutionFailed, err)
	}
	return result, nil
}

// HasHook reports whether HookName has any registered handler.
func (s *System) HasHook(hook HookName) bool {
	if s.sys == nil {
		return false
	}
	return s.sys.Registry().HasHook(plugin.HookName(hook))
}

// Plugins returns the loaded plugins' metadata.
func (s *System) Plugins() []PluginInfo {
	if s.sys == nil {
		return nil
	}
	plugins := s.sys.Plugins()
	out := make([]PluginInfo, 0, len(plugins))
	for _, p := range plugins {
		out = append(out, PluginInfo{
			Name:   p.Name,
			Status: string(p.Status),
		})
	}
	return out
}

// Close releases all runtimes and unloads all plugins.
func (s *System) Close(ctx context.Context) error {
	if s.sys == nil {
		return nil
	}
	err := s.sys.Close(ctx)
	s.sys = nil
	return err
}

// ParseManifest parses a TOML capability manifest from bytes.
func ParseManifest(data []byte) (*Manifest, error) {
	var m Manifest
	if err := toml.Unmarshal(data, &m); err != nil {
		return nil, fmt.Errorf("parsing manifest: %w", err)
	}
	if err := m.Validate(); err != nil {
		return nil, fmt.Errorf("validating manifest: %w", err)
	}
	return &m, nil
}

// NewSystem builds a per-tenant System from in-memory sources.
func NewSystem(
	ctx context.Context,
	rtConfig RuntimeConfig,
	hostConfig HostConfig,
	sources []PluginSource,
	hookOpts HookOptions,
) (*System, error) {
	logger := rtConfig.Logger
	if logger == nil {
		logger = func(string) {}
	}

	for _, s := range sources {
		if s.Manifest != nil {
			if err := s.Manifest.Validate(); err != nil {
				return nil, fmt.Errorf("invalid manifest for %s: %w", s.Name, err)
			}
		}
	}

	var db hostfunctions.DBExecutor
	if hostConfig.DB != nil {
		db = hostConfig.DB
	}

	internalSources := convertPluginSources(sources)
	ps, err := bootstrap.NewPluginSystemFromSources(
		ctx,
		convertRuntimeConfig(rtConfig),
		bootstrap.HostConfig{
			HTTPClient: hostConfig.HTTPClient,
			DB:         db,
		},
		internalSources,
		convertHookOptions(hookOpts),
		logger,
	)
	if err != nil {
		return nil, err
	}

	return &System{
		sys: ps,
	}, nil
}
