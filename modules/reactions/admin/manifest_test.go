package admin_test

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/modules/reactions/admin"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestManifest(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - read later entry validates",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			manifest := admin.Manifest()
			require.NoError(t, manifest.Validate())
			require.Len(t, manifest.MenuEntries, 1)
			assert.Equal(t, "Read later", manifest.MenuEntries[0].Label)
			assert.Equal(t, "/read-later", manifest.MenuEntries[0].Path)
			assert.Equal(t, "bookmark", manifest.MenuEntries[0].Icon)
		})
	}
}
