package api_test

import (
	"testing"

	"github.com/aristorinjuang/lesstruct/modules/reactions/api"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestCursor_RoundTrip(t *testing.T) {
	tests := []struct {
		name      string
		readLater int64
		contentID int
	}{
		{
			name:      "success - encodes and decodes",
			readLater: 1700000000,
			contentID: 42,
		},
		{
			name:      "success - empty cursor is first page",
			readLater: 0,
			contentID: 0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if tt.readLater == 0 {
				afterTime, afterID, err := api.DecodeCursor("")
				require.NoError(t, err)
				assert.Equal(t, int64(0), afterTime)
				assert.Equal(t, 0, afterID)
				return
			}
			cursor := api.EncodeCursor(tt.readLater, tt.contentID)
			afterTime, afterID, err := api.DecodeCursor(cursor)
			require.NoError(t, err)
			assert.Equal(t, tt.readLater, afterTime)
			assert.Equal(t, tt.contentID, afterID)
		})
	}
}

func TestCursor_Invalid(t *testing.T) {
	tests := []struct {
		name   string
		cursor string
	}{
		{
			name:   "error - not base64",
			cursor: "!!!",
		},
		{
			name:   "error - missing separator",
			cursor: "YWJj",
		},
		{
			name:   "error - zero time",
			cursor: api.EncodeCursor(0, 1),
		},
		{
			name:   "error - zero content",
			cursor: api.EncodeCursor(123, 0),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, _, err := api.DecodeCursor(tt.cursor)
			require.Error(t, err)
			assert.ErrorIs(t, err, api.ErrInvalidCursor)
		})
	}
}
