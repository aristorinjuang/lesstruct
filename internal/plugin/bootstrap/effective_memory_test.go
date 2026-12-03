package bootstrap

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/aristorinjuang/lesstruct/internal/plugin/runtime"
	"github.com/stretchr/testify/assert"
)

func TestEffectiveMaxMemoryBytes(t *testing.T) {
	tests := []struct {
		name     string
		base     uint64
		manifest *capability.Manifest
		expected uint64
	}{
		{
			name:     "success - no manifest uses base",
			base:     64 * 1024 * 1024,
			manifest: nil,
			expected: 64 * 1024 * 1024,
		},
		{
			name:     "success - zero base defaults to 64MB",
			base:     0,
			manifest: nil,
			expected: 64 * 1024 * 1024,
		},
		{
			name: "success - manifest lower caps base",
			base: 64 * 1024 * 1024,
			manifest: &capability.Manifest{
				Name:        "x",
				Version:     "1.0.0",
				MaxMemoryMB: 1,
			},
			expected: 1 * 1024 * 1024,
		},
		{
			name: "success - manifest higher capped to base",
			base: 64 * 1024 * 1024,
			manifest: &capability.Manifest{
				Name:        "x",
				Version:     "1.0.0",
				MaxMemoryMB: 512,
			},
			expected: 64 * 1024 * 1024,
		},
		{
			name: "success - zero manifest uses base",
			base: 64 * 1024 * 1024,
			manifest: &capability.Manifest{
				Name:    "x",
				Version: "1.0.0",
			},
			expected: 64 * 1024 * 1024,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := runtime.RuntimeConfig{MaxMemoryBytes: tt.base}
			assert.Equal(t, tt.expected, effectiveMaxMemoryBytes(cfg, tt.manifest))
		})
	}
}
