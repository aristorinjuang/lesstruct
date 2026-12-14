package kernel

import (
	"context"
	"fmt"
	"log"
	"log/slog"
	"os"
	"runtime"
	"time"
)

// defaultLogger writes to stderr. It backs the DefaultLogger fallback so a
// handler built without a logger still surfaces failures instead of
// discarding them.
type defaultLogger struct {
	inner *log.Logger
}

func (l defaultLogger) Info(format string, args ...any) {
	_ = l.inner.Output(2, fmt.Sprintf(format, args...))
}

func (l defaultLogger) Error(format string, args ...any) {
	_ = l.inner.Output(2, fmt.Sprintf(format, args...))
}

// slogLogger adapts a *slog.Logger to the printf-style Logger contract. The
// format is expanded with fmt.Sprintf before the call, because slog's own
// methods treat trailing arguments as key-value pairs: forwarding a printf
// call unchanged would print the format string and append "!BADKEY".
type slogLogger struct {
	inner *slog.Logger
}

func (l slogLogger) Info(format string, args ...any) {
	l.log(slog.LevelInfo, format, args...)
}

func (l slogLogger) Error(format string, args ...any) {
	l.log(slog.LevelError, format, args...)
}

// log formats printf-style arguments exactly like DefaultLogger (always
// Sprintf, so an escaped %% collapses the same way), drops records below
// the inner logger's enabled level, and records the caller's PC so
// AddSource points at the call site rather than this adapter.
func (l slogLogger) log(level slog.Level, format string, args ...any) {
	ctx := context.Background()
	if !l.inner.Enabled(ctx, level) {
		return
	}
	message := fmt.Sprintf(format, args...)
	var pcs [1]uintptr
	runtime.Callers(3, pcs[:])
	record := slog.NewRecord(time.Now(), level, message, pcs[0])
	_ = l.inner.Handler().Handle(ctx, record)
}

// Logger is the printf-style logging contract modules use.
//
// Core adapts *util.Logger to it; tests and fixtures may supply any sink.
// Messages use fmt-style verbs, matching the util.Logger convention. A
// *slog.Logger satisfies this interface structurally but must not be passed
// directly: slog interprets the arguments as key-value pairs, not printf
// verbs. Wrap one with NewSlogLogger instead.
type Logger interface {
	Info(format string, args ...any)
	Error(format string, args ...any)
}

// DefaultLogger returns a Logger writing to stderr. Composition roots that
// cannot supply a real logger must prefer it over a discard sink: upload and
// generation failures would otherwise answer 500 with no trace.
func DefaultLogger() Logger {
	return defaultLogger{inner: log.New(os.Stderr, "[lesstruct] ", log.LstdFlags)}
}

// NewSlogLogger adapts a *slog.Logger to Logger, formatting printf-style
// arguments before delegating so callers keep the kernel's fmt conventions.
// A nil logger yields nil, matching the nil-degrades-to-discard convention
// of the composition roots that pass it on.
func NewSlogLogger(logger *slog.Logger) Logger {
	if logger == nil {
		return nil
	}
	return slogLogger{inner: logger}
}
