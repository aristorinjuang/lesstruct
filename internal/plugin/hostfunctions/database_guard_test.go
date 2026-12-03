package hostfunctions

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/plugin/capability"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCheckDBPermissionBypassShapes(t *testing.T) {
	tests := []struct {
		name       string
		manifest   *capability.Manifest
		query      string
		operation  string
		wantErr    bool
		errContain string
	}{
		{
			name: "success - join passes with first table permission",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"read:content"},
				},
			},
			query:     "SELECT c.* FROM content_items c JOIN users u ON c.user_id = u.id",
			operation: "read",
			wantErr:   false,
		},
		{
			name: "success - subquery passes with outer table permission",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"read:content"},
				},
			},
			query:     "SELECT * FROM content_items WHERE id IN (SELECT content_id FROM media_files)",
			operation: "read",
			wantErr:   false,
		},
		{
			name: "error - line comment rejected",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"read:content"},
				},
			},
			query:      "SELECT * FROM content_items -- bypass",
			operation:  "read",
			wantErr:    true,
			errContain: "comments",
		},
		{
			name: "error - block comment rejected",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"read:content"},
				},
			},
			query:      "SELECT * FROM content_items /* bypass */",
			operation:  "read",
			wantErr:    true,
			errContain: "comments",
		},
		{
			name: "error - two statements rejected",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"read:content", "write:users"},
				},
			},
			query:      "SELECT * FROM content_items; DELETE FROM users",
			operation:  "read",
			wantErr:    true,
			errContain: "multiple statements",
		},
		{
			name: "error - stacked exec rejected",
			manifest: &capability.Manifest{
				Capabilities: capability.Capabilities{
					Database: []string{"write:content"},
				},
			},
			query:      "UPDATE content_items SET title = ?; SELECT * FROM users",
			operation:  "write",
			wantErr:    true,
			errContain: "multiple statements",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := checkDBPermission(tt.manifest, tt.query, tt.operation)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errContain != "" {
					assert.Contains(t, err.Error(), tt.errContain)
				}
				return
			}
			require.NoError(t, err)
		})
	}
}
