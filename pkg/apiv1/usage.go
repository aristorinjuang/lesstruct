package client

import "encoding/json"

// TokenUsage is the provider token accounting of one generation run,
// summed over every model call the run made. CompletionTokens includes
// ReasoningTokens. Hosts meter a run from these counts: DataUsage reads
// them from a successful generate answer, GenerationJob.Usage from a polled
// job, and APIError.Usage from a failed run's error details. The second
// return value of each accessor reports whether the payload carried usage
// at all.
type TokenUsage struct {
	PromptTokens     int64 `json:"promptTokens"`
	CompletionTokens int64 `json:"completionTokens"`
	ReasoningTokens  int64 `json:"reasoningTokens"`
	TotalTokens      int64 `json:"totalTokens"`
}

// IsZero reports whether no model call reported any token usage.
func (u TokenUsage) IsZero() bool {
	return u == (TokenUsage{})
}

// DataUsage returns the token usage carried by a generate data payload (or
// a finished job's result payload), and whether it carried usage at all. A
// generate data object, a job result, and an error details object all carry
// the usage under the same key, so one decoder serves each accessor.
func DataUsage(data json.RawMessage) (TokenUsage, bool) {
	if len(data) == 0 {
		return TokenUsage{}, false
	}
	var envelope struct {
		Usage *TokenUsage `json:"usage"`
	}
	if err := json.Unmarshal(data, &envelope); err != nil || envelope.Usage == nil {
		return TokenUsage{}, false
	}
	return *envelope.Usage, true
}
