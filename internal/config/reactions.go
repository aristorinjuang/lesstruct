package config

import (
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"github.com/BurntSushi/toml"
)

type reactionsConfigFile struct {
	Reactions ReactionsConfig `toml:"reactions"`
}

// ReactionsConfig is the optional [reactions] block from config.toml. When
// disabled, both gestures are hard-disabled: reaction routes are unmounted
// and answer 404, and the admin UI hides the Read later surface.
// An absent block yields defaults: enabled, both gestures on, cap 20,
// counts shown, every type except "page".
type ReactionsConfig struct {
	Enabled    *bool    `toml:"enabled"`
	Clap       *bool    `toml:"clap"`
	ReadLater  *bool    `toml:"read_later"`
	MaxClaps   *int     `toml:"max_claps"`
	ShowCounts *bool    `toml:"show_counts"`
	PostTypes  []string `toml:"post_types"`
}

// IsEnabled reports whether reactions are enabled. The zero value (absent
// block or absent key) means enabled, so existing deployments without a
// [reactions] block keep the feature.
func (c ReactionsConfig) IsEnabled() bool {
	return c.Enabled == nil || *c.Enabled
}

// IsClapEnabled reports whether claps are enabled.
func (c ReactionsConfig) IsClapEnabled() bool {
	return c.Clap == nil || *c.Clap
}

// IsReadLaterEnabled reports whether Read Later is enabled.
func (c ReactionsConfig) IsReadLaterEnabled() bool {
	return c.ReadLater == nil || *c.ReadLater
}

// EffectiveMaxClaps returns the configured cap, falling back to 20 when
// unset or non-positive.
func (c ReactionsConfig) EffectiveMaxClaps() int {
	if c.MaxClaps == nil || *c.MaxClaps <= 0 {
		return 20
	}
	return *c.MaxClaps
}

// IsShowCountsEnabled reports whether public counts are shown.
func (c ReactionsConfig) IsShowCountsEnabled() bool {
	return c.ShowCounts == nil || *c.ShowCounts
}

// LoadReactions reads the optional [reactions] block from the same config.toml
// that supplies post types and homepage sections. It mirrors LoadComments: a
// missing config directory or file yields a zero-value ReactionsConfig (fully
// backward compatible).
func LoadReactions(cfg *Config) (ReactionsConfig, error) {
	if cfg == nil {
		return ReactionsConfig{}, fmt.Errorf("config cannot be nil")
	}
	if strings.Contains(cfg.ConfigFile, "/") || strings.Contains(
		cfg.ConfigFile,
		"\\",
	) || strings.Contains(cfg.ConfigFile, "..") {
		return ReactionsConfig{}, fmt.Errorf(
			"CONFIG_FILE must not contain path separators or parent directory references",
		)
	}
	if _, err := os.Stat(cfg.ConfigDir); err != nil {
		if os.IsNotExist(err) {
			return ReactionsConfig{}, nil
		}
		return ReactionsConfig{}, fmt.Errorf(
			"failed to access config directory %s: %w",
			cfg.ConfigDir,
			err,
		)
	}
	configPath := filepath.Join(cfg.ConfigDir, cfg.ConfigFile)
	data, err := os.ReadFile(configPath)
	if err != nil {
		return ReactionsConfig{}, nil
	}
	var rcf reactionsConfigFile
	if err := toml.Unmarshal(data, &rcf); err != nil {
		return ReactionsConfig{}, fmt.Errorf("failed to parse reactions config: %w", err)
	}
	return rcf.Reactions, nil
}
