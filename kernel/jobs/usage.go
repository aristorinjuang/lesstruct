package jobs

import (
	"context"
	"sync"
)

// usageRecorderKey is the context key carrying a usage recorder.
type usageRecorderKey struct{}

// TokenUsage is the provider token accounting of one generation run: prompt,
// completion (which includes reasoning), reasoning and total tokens summed
// over every model call the run made. A host meters a run from these counts;
// a zero TokenUsage means no call reported usage.
type TokenUsage struct {
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}

// Add returns the token counts of u and other combined.
func (u TokenUsage) Add(other TokenUsage) TokenUsage {
	return TokenUsage{
		PromptTokens:     u.PromptTokens + other.PromptTokens,
		CompletionTokens: u.CompletionTokens + other.CompletionTokens,
		ReasoningTokens:  u.ReasoningTokens + other.ReasoningTokens,
		TotalTokens:      u.TotalTokens + other.TotalTokens,
	}
}

// IsZero reports whether no model call reported any token usage.
func (u TokenUsage) IsZero() bool {
	return u == (TokenUsage{})
}

// WithUsageRecorder attaches recorder to ctx. Work that calls a token-using
// provider reports through ReportUsage; the caller reads the accumulated
// counts back from recorder after the work returns, on success and failure
// alike.
func WithUsageRecorder(ctx context.Context, recorder *UsageRecorder) context.Context {
	if recorder == nil {
		return ctx
	}
	return context.WithValue(ctx, usageRecorderKey{}, recorder)
}

// ReportUsage records one model call's token usage on the recorder attached
// to ctx. Without a recorder it does nothing, so shared generation code need
// not know whether its caller meters usage.
func ReportUsage(ctx context.Context, usage TokenUsage) {
	if ctx == nil {
		return
	}
	if recorder, ok := ctx.Value(usageRecorderKey{}).(*UsageRecorder); ok && recorder != nil {
		recorder.Record(usage)
	}
}

// UsageRecorder accumulates the token usage reported over one run. It is
// safe for concurrent use.
type UsageRecorder struct {
	mu    sync.Mutex
	usage TokenUsage
}

// Record adds one model call's usage to the accumulated counts. Negative
// counts from a misbehaving provider are dropped to zero so metering never
// goes backwards.
func (r *UsageRecorder) Record(usage TokenUsage) {
	usage.PromptTokens = max(usage.PromptTokens, 0)
	usage.CompletionTokens = max(usage.CompletionTokens, 0)
	usage.ReasoningTokens = max(usage.ReasoningTokens, 0)
	usage.TotalTokens = max(usage.TotalTokens, 0)
	r.mu.Lock()
	defer r.mu.Unlock()
	r.usage = r.usage.Add(usage)
}

// Usage returns the accumulated token counts.
func (r *UsageRecorder) Usage() TokenUsage {
	r.mu.Lock()
	defer r.mu.Unlock()
	return r.usage
}

// NewUsageRecorder builds an empty UsageRecorder.
func NewUsageRecorder() *UsageRecorder {
	return &UsageRecorder{}
}
