package kernel

import (
	"fmt"
	"log"
	"os"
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

// Logger is the printf-style logging contract modules use.
//
// Core adapts *util.Logger to it; tests and fixtures may supply any sink.
// Messages use fmt-style verbs, matching the util.Logger convention.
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
