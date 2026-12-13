package jobs_test

import (
	"context"
	"sync"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/stretchr/testify/assert"
)

func TestTokenUsageAdd(t *testing.T) {
	tests := []struct {
		name     string
		left     jobs.TokenUsage
		right    jobs.TokenUsage
		expected jobs.TokenUsage
	}{
		{
			name:     "success - sums every counter",
			left:     jobs.TokenUsage{PromptTokens: 10, CompletionTokens: 20, ReasoningTokens: 5, TotalTokens: 30},
			right:    jobs.TokenUsage{PromptTokens: 1, CompletionTokens: 2, ReasoningTokens: 1, TotalTokens: 3},
			expected: jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 22, ReasoningTokens: 6, TotalTokens: 33},
		},
		{
			name:     "success - zero plus usage is the usage",
			left:     jobs.TokenUsage{},
			right:    jobs.TokenUsage{PromptTokens: 7, CompletionTokens: 8, ReasoningTokens: 3, TotalTokens: 15},
			expected: jobs.TokenUsage{PromptTokens: 7, CompletionTokens: 8, ReasoningTokens: 3, TotalTokens: 15},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.left.Add(tt.right))
			assert.False(t, tt.expected.IsZero())
		})
	}
}

func TestUsageRecorderReport(t *testing.T) {
	first := jobs.TokenUsage{PromptTokens: 10, CompletionTokens: 1024, ReasoningTokens: 1024, TotalTokens: 1034}
	second := jobs.TokenUsage{PromptTokens: 12, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 52}

	tests := []struct {
		name     string
		attach   bool
		reports  []jobs.TokenUsage
		expected jobs.TokenUsage
	}{
		{
			name:     "success - accumulates every reported call",
			attach:   true,
			reports:  []jobs.TokenUsage{first, second},
			expected: jobs.TokenUsage{PromptTokens: 22, CompletionTokens: 1064, ReasoningTokens: 1033, TotalTokens: 1086},
		},
		{
			name:     "success - reporting without a recorder is a no-op",
			attach:   false,
			reports:  []jobs.TokenUsage{first},
			expected: jobs.TokenUsage{},
		},
		{
			name:     "success - negative counts are dropped to zero",
			attach:   true,
			reports:  []jobs.TokenUsage{{PromptTokens: -5, CompletionTokens: 8, ReasoningTokens: -1, TotalTokens: -3}},
			expected: jobs.TokenUsage{PromptTokens: 0, CompletionTokens: 8, ReasoningTokens: 0, TotalTokens: 0},
		},
		{
			name:     "success - no reports stays zero",
			attach:   true,
			reports:  nil,
			expected: jobs.TokenUsage{},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			recorder := jobs.NewUsageRecorder()
			ctx := context.Background()
			if tt.attach {
				ctx = jobs.WithUsageRecorder(ctx, recorder)
			}
			for _, usage := range tt.reports {
				jobs.ReportUsage(ctx, usage)
			}
			assert.Equal(t, tt.expected, recorder.Usage())
			assert.Equal(t, tt.expected == (jobs.TokenUsage{}), recorder.Usage().IsZero())
		})
	}
}

func TestUsageRecorderConcurrent(t *testing.T) {
	recorder := jobs.NewUsageRecorder()
	ctx := jobs.WithUsageRecorder(context.Background(), recorder)
	one := jobs.TokenUsage{PromptTokens: 1, CompletionTokens: 2, ReasoningTokens: 1, TotalTokens: 3}

	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			jobs.ReportUsage(ctx, one)
		})
	}
	wg.Wait()

	assert.Equal(
		t,
		jobs.TokenUsage{PromptTokens: 8, CompletionTokens: 16, ReasoningTokens: 8, TotalTokens: 24},
		recorder.Usage(),
	)
}
