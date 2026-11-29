package config_test

import (
	"os"
	"path/filepath"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/config"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestLoadReactions_NoConfigDir(t *testing.T) {
	cfg := &config.Config{
		ConfigDir:  "nonexistent-config-dir",
		ConfigFile: "config.toml",
	}

	rc, err := config.LoadReactions(cfg)
	require.NoError(t, err, "missing config dir should not error")
	assert.True(t, rc.IsEnabled())
	assert.True(t, rc.IsClapEnabled())
	assert.True(t, rc.IsReadLaterEnabled())
	assert.Equal(t, 20, rc.EffectiveMaxClaps())
	assert.True(t, rc.IsShowCountsEnabled())
}

func TestLoadReactions_NoFile(t *testing.T) {
	tempDir := t.TempDir()
	cfg := &config.Config{
		ConfigDir:  tempDir,
		ConfigFile: "config.toml",
	}

	rc, err := config.LoadReactions(cfg)
	require.NoError(t, err)
	assert.True(t, rc.IsEnabled())
}

func TestLoadReactions_FullBlock(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.toml")
	content := "[reactions]\nenabled = true\nclap = true\nread_later = false\nmax_claps = 5\nshow_counts = false\npost_types = [\"post\"]\n"
	require.NoError(t, os.WriteFile(configPath, []byte(content), 0644))

	cfg := &config.Config{
		ConfigDir:  tempDir,
		ConfigFile: "config.toml",
	}

	rc, err := config.LoadReactions(cfg)
	require.NoError(t, err)
	assert.True(t, rc.IsEnabled())
	assert.True(t, rc.IsClapEnabled())
	assert.False(t, rc.IsReadLaterEnabled())
	assert.Equal(t, 5, rc.EffectiveMaxClaps())
	assert.False(t, rc.IsShowCountsEnabled())
	assert.Equal(t, []string{"post"}, rc.PostTypes)
}

func TestLoadReactions_Disabled(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.toml")
	require.NoError(t, os.WriteFile(configPath, []byte("[reactions]\nenabled = false\n"), 0644))

	cfg := &config.Config{
		ConfigDir:  tempDir,
		ConfigFile: "config.toml",
	}

	rc, err := config.LoadReactions(cfg)
	require.NoError(t, err)
	assert.False(t, rc.IsEnabled())
}

func TestLoadReactions_ParseError(t *testing.T) {
	tempDir := t.TempDir()
	configPath := filepath.Join(tempDir, "config.toml")
	require.NoError(t, os.WriteFile(configPath, []byte("[reactions\nenabled = false\n"), 0644))

	cfg := &config.Config{
		ConfigDir:  tempDir,
		ConfigFile: "config.toml",
	}

	_, err := config.LoadReactions(cfg)
	require.Error(t, err)
}

func TestLoadReactions_NilConfig(t *testing.T) {
	_, err := config.LoadReactions(nil)
	require.Error(t, err)
}

func TestLoadReactions_PathTraversalRejected(t *testing.T) {
	cfg := &config.Config{
		ConfigDir:  "config",
		ConfigFile: "../../etc/passwd",
	}

	_, err := config.LoadReactions(cfg)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "path separators")
}
