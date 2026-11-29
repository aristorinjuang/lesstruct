package commerce

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/app"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestConfigExtrasBlocks(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - returns non-nil map",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := &state{configExtras: map[string]any{}}
			blocks := s.configExtrasBlocks()
			require.NotNil(t, blocks)
		})
	}
}

func TestConfigExtras_ChainsBlogExtras(t *testing.T) {
	tests := []struct {
		name          string
		previous      map[string]any
		blocks        map[string]any
		wantReactions bool
		wantCatalog   bool
	}{
		{
			name: "success - preserves blog reactions block",
			previous: map[string]any{
				"reactions": map[string]any{"enabled": true},
			},
			blocks:        map[string]any{"catalog": map[string]any{}},
			wantReactions: true,
			wantCatalog:   true,
		},
		{
			name:          "success - nil previous still serves commerce blocks",
			previous:      nil,
			blocks:        map[string]any{"catalog": map[string]any{}},
			wantReactions: false,
			wantCatalog:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var previous func() map[string]any
			if tt.previous != nil {
				previous = func() map[string]any {
					return tt.previous
				}
			}
			blocks := func() map[string]any {
				return tt.blocks
			}
			merged := app.ChainConfigExtras(previous, blocks)()
			require.NotNil(t, merged)
			_, hasReactions := merged["reactions"]
			assert.Equal(t, tt.wantReactions, hasReactions)
			_, hasCatalog := merged["catalog"]
			assert.Equal(t, tt.wantCatalog, hasCatalog)
		})
	}
}
