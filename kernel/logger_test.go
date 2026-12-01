package kernel_test

import (
	"io"
	"os"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestDefaultLogger(t *testing.T) {
	tests := []struct {
		name  string
		level string
		want  string
	}{
		{
			name:  "info writes to stderr",
			level: "info",
			want:  "hello world",
		},
		{
			name:  "error writes to stderr",
			level: "error",
			want:  "boom 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			old := os.Stderr
			r, w, err := os.Pipe()
			require.NoError(t, err)
			os.Stderr = w
			defer func() { os.Stderr = old }()

			logger := kernel.DefaultLogger()
			require.NotNil(t, logger)

			if tt.level == "info" {
				logger.Info("hello %s", "world")
			} else {
				logger.Error("boom %d", 1)
			}
			require.NoError(t, w.Close())
			os.Stderr = old

			out, err := io.ReadAll(r)
			require.NoError(t, err)
			assert.Contains(t, string(out), tt.want)
		})
	}
}
