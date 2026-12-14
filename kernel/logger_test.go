package kernel_test

import (
	"bytes"
	"io"
	"log/slog"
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

func TestNewSlogLogger(t *testing.T) {
	tests := []struct {
		name  string
		level string
		want  string
	}{
		{
			name:  "success - info formats printf arguments",
			level: "info",
			want:  "hello world",
		},
		{
			name:  "success - error formats printf arguments",
			level: "error",
			want:  "boom 1",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var buf bytes.Buffer
			logger := kernel.NewSlogLogger(slog.New(slog.NewTextHandler(&buf, nil)))
			require.NotNil(t, logger)

			if tt.level == "info" {
				logger.Info("hello %s", "world")
			} else {
				logger.Error("boom %d", 1)
			}
			assert.Contains(t, buf.String(), tt.want)
			assert.NotContains(t, buf.String(), "!BADKEY")
			assert.NotContains(t, buf.String(), "%s")
			assert.NotContains(t, buf.String(), "%d")
		})
	}

	t.Run("success - nil slog logger yields nil", func(t *testing.T) {
		assert.Nil(t, kernel.NewSlogLogger(nil))
	})

	t.Run("success - zero-argument escaped percent collapses like Sprintf", func(t *testing.T) {
		var buf bytes.Buffer
		logger := kernel.NewSlogLogger(slog.New(slog.NewTextHandler(&buf, nil)))
		require.NotNil(t, logger)
		logger.Info("100%% done")
		assert.Contains(t, buf.String(), "100% done")
		assert.NotContains(t, buf.String(), "%!")
	})

	t.Run("success - source attribution points at the caller", func(t *testing.T) {
		var buf bytes.Buffer
		logger := kernel.NewSlogLogger(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{AddSource: true})))
		require.NotNil(t, logger)
		logger.Info("hello %s", "world")
		assert.Contains(t, buf.String(), "logger_test.go")
		assert.NotContains(t, buf.String(), "kernel/logger.go")
	})

	t.Run("success - a disabled level emits nothing", func(t *testing.T) {
		var buf bytes.Buffer
		logger := kernel.NewSlogLogger(slog.New(slog.NewTextHandler(&buf, &slog.HandlerOptions{Level: slog.LevelError})))
		require.NotNil(t, logger)
		logger.Info("hello %s", "world")
		assert.Empty(t, buf.String())
	})
}
