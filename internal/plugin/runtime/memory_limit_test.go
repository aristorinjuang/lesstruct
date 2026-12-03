package runtime

import (
	"testing"

	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestMemoryLimitPages(t *testing.T) {
	tests := []struct {
		name         string
		maxBytes     uint64
		expected     uint32
		wantErr      bool
		errContain   string
	}{
		{
			name:     "success - exactly one page",
			maxBytes: 65536,
			expected: 1,
			wantErr:  false,
		},
		{
			name:     "success - default 64MB",
			maxBytes: 64 * 1024 * 1024,
			expected: 1024,
			wantErr:  false,
		},
		{
			name:     "success - rounds down partial page",
			maxBytes: 65536*3 + 1000,
			expected: 3,
			wantErr:  false,
		},
		{
			name:       "error - less than one page",
			maxBytes:   1000,
			wantErr:    true,
			errContain: "less than one page",
		},
		{
			name:       "error - zero bytes",
			maxBytes:   0,
			wantErr:    true,
			errContain: "less than one page",
		},
		{
			name:       "error - exceeds maximum pages",
			maxBytes:   uint64(65537) * 65536,
			wantErr:    true,
			errContain: "exceeds",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			pages, err := memoryLimitPages(tt.maxBytes)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errContain != "" {
					assert.Contains(t, err.Error(), tt.errContain)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.expected, pages)
		})
	}
}
