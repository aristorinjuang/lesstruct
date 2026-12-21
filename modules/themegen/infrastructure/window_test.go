package infrastructure_test

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/modules/themegen/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIThemeServiceCallWindows(t *testing.T) {
	validResponse := `{"choices":[{"message":{"role":"assistant","content":"{\"name\":\"midnight-serif\",\"rationale\":\"Dark.\",\"files\":{\"static/base.css\":\":root{}\"}}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":40,"total_tokens":51,"completion_tokens_details":{"reasoning_tokens":9}}}`
	truncatedResponse := `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":1024,"total_tokens":1034,"completion_tokens_details":{"reasoning_tokens":1024}}}`

	truncatedUsage := jobs.TokenUsage{PromptTokens: 10, CompletionTokens: 1024, ReasoningTokens: 1024, TotalTokens: 1034}
	validUsage := jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51}

	tests := []struct {
		name         string
		responses    []string
		delays       []time.Duration
		window       time.Duration
		tokens       int
		rate         int
		wantName     string
		wantErrIs    error
		wantNotErrIs error
		wantCalls    int
		wantUsage    jobs.TokenUsage
		wantErr      bool
	}{
		{
			name:      "success - retry after a truncated attempt gets its own full window",
			responses: []string{truncatedResponse, validResponse},
			delays:    []time.Duration{80 * time.Millisecond, 80 * time.Millisecond},
			window:    150 * time.Millisecond,
			tokens:    1024,
			rate:      100000,
			wantName:  "midnight-serif",
			wantCalls: 2,
			wantUsage: jobs.TokenUsage{
				PromptTokens:     truncatedUsage.PromptTokens + validUsage.PromptTokens,
				CompletionTokens: truncatedUsage.CompletionTokens + validUsage.CompletionTokens,
				ReasoningTokens:  truncatedUsage.ReasoningTokens + validUsage.ReasoningTokens,
				TotalTokens:      truncatedUsage.TotalTokens + validUsage.TotalTokens,
			},
			wantErr: false,
		},
		{
			name:         "error - a call that times out is not retried",
			responses:    []string{validResponse},
			delays:       []time.Duration{600 * time.Millisecond},
			window:       50 * time.Millisecond,
			tokens:       1024,
			rate:         100000,
			wantErrIs:    themegendomain.ErrGenerationTimeout,
			wantNotErrIs: themegendomain.ErrOutputBudgetExhausted,
			wantCalls:    1,
			wantUsage:    jobs.TokenUsage{},
			wantErr:      true,
		},
		{
			name:         "error - a retry that times out reports the timeout with the first attempt usage",
			responses:    []string{truncatedResponse, validResponse},
			delays:       []time.Duration{0, 600 * time.Millisecond},
			window:       50 * time.Millisecond,
			tokens:       1024,
			rate:         100000,
			wantErrIs:    themegendomain.ErrGenerationTimeout,
			wantNotErrIs: themegendomain.ErrOutputBudgetExhausted,
			wantCalls:    2,
			wantUsage:    truncatedUsage,
			wantErr:      true,
		},
		{
			// First attempt: 500 tokens at 1000/s truncates to 0s, so the
			// 50ms floor governs. The doubled retry (1000 tokens) derives
			// a 1s window, so a 150ms retry succeeds only if requestChat
			// scales the deadline to the retry budget.
			name:      "success - retry window scales with the doubled token budget",
			responses: []string{truncatedResponse, validResponse},
			delays:    []time.Duration{0, 150 * time.Millisecond},
			window:    50 * time.Millisecond,
			tokens:    500,
			rate:      1000,
			wantName:  "midnight-serif",
			wantCalls: 2,
			wantUsage: jobs.TokenUsage{
				PromptTokens:     truncatedUsage.PromptTokens + validUsage.PromptTokens,
				CompletionTokens: truncatedUsage.CompletionTokens + validUsage.CompletionTokens,
				ReasoningTokens:  truncatedUsage.ReasoningTokens + validUsage.ReasoningTokens,
				TotalTokens:      truncatedUsage.TotalTokens + validUsage.TotalTokens,
			},
			wantErr: false,
		},
		{
			// 1000 tokens at 1000/s derives a 1s window above the 50ms
			// floor, so a 150ms first call succeeds only if the
			// token-derived term overrides the floor.
			name:      "success - token-derived window overrides the floor on the first call",
			responses: []string{validResponse},
			delays:    []time.Duration{150 * time.Millisecond},
			window:    50 * time.Millisecond,
			tokens:    1000,
			rate:      1000,
			wantName:  "midnight-serif",
			wantCalls: 1,
			wantUsage: validUsage,
			wantErr:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls atomic.Int32
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				index := int(calls.Add(1) - 1)
				if index < len(tt.delays) && tt.delays[index] > 0 {
					select {
					case <-time.After(tt.delays[index]):
					case <-r.Context().Done():
						return
					}
				}
				if index >= len(tt.responses) {
					index = len(tt.responses) - 1
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.responses[index]))
			}))
			defer server.Close()

			recorder := jobs.NewUsageRecorder()
			ctx := jobs.WithUsageRecorder(context.Background(), recorder)
			svc := infrastructure.NewOpenAIThemeService(
				"key",
				server.URL,
				"model",
				infrastructure.WithMaxCompletionTokens(tt.tokens),
				infrastructure.WithMinTokensPerSecond(tt.rate),
				infrastructure.WithWindowFloor(tt.window),
			)
			brief := themegendomain.NewBrief("A dark theme", "dark", false)
			theme, err := svc.GenerateTheme(ctx, brief, themegendomain.EditionBlog, themegendomain.ThemeSources{})

			assert.Equal(t, tt.wantCalls, int(calls.Load()))
			assert.Equal(t, tt.wantUsage, recorder.Usage())
			if tt.wantErr {
				require.Error(t, err)
				require.ErrorIs(t, err, tt.wantErrIs)
				if tt.wantNotErrIs != nil {
					assert.False(t, errors.Is(err, tt.wantNotErrIs))
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, theme.Name)
		})
	}
}

func TestOpenAIThemeServiceGenerationBudget(t *testing.T) {
	tests := []struct {
		name     string
		opts     []infrastructure.Option
		expected time.Duration
		wantErr  bool
	}{
		{
			name:     "success - defaults size three rounds at 100 tokens per second",
			opts:     nil,
			expected: 5895 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - non-positive options select the defaults",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(0),
				infrastructure.WithMinTokensPerSecond(0),
				infrastructure.WithWindowFloor(0),
			},
			expected: 5895 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - the window floor dominates small budgets",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(1024),
			},
			expected: 360 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - a configured throughput shrinks the windows",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(65536),
				infrastructure.WithMinTokensPerSecond(1000),
			},
			expected: 588 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - a configured floor grows the windows",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(65536),
				infrastructure.WithWindowFloor(700 * time.Second),
			},
			expected: 6030 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - extreme token budgets clamp at the maximum call window",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(1000000000000),
			},
			expected: 518400 * time.Second,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := infrastructure.NewOpenAIThemeService("key", "http://127.0.0.1:1", "model", tt.opts...)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.GenerationBudget())
		})
	}
}

func TestOpenAIThemeServiceReviseBudget(t *testing.T) {
	tests := []struct {
		name     string
		opts     []infrastructure.Option
		expected time.Duration
		wantErr  bool
	}{
		{
			name:     "success - defaults size four rounds at 100 tokens per second",
			opts:     nil,
			expected: 7860 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - the window floor dominates small budgets",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(1024),
			},
			expected: 480 * time.Second,
			wantErr:  false,
		},
		{
			name: "success - a configured floor grows the windows",
			opts: []infrastructure.Option{
				infrastructure.WithMaxCompletionTokens(65536),
				infrastructure.WithWindowFloor(700 * time.Second),
			},
			expected: 8040 * time.Second,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := infrastructure.NewOpenAIThemeService("key", "http://127.0.0.1:1", "model", tt.opts...)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.ReviseBudget())
		})
	}
}

func TestOpenAIThemeServiceCanceledNotTimeout(t *testing.T) {
	validResponse := `{"choices":[{"message":{"role":"assistant","content":"{\"name\":\"midnight-serif\",\"rationale\":\"Dark.\",\"files\":{\"static/base.css\":\":root{}\"}}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":40,"total_tokens":51}}`

	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(validResponse))
	}))
	defer server.Close()

	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	svc := infrastructure.NewOpenAIThemeService(
		"key",
		server.URL,
		"model",
		infrastructure.WithMaxCompletionTokens(1024),
		infrastructure.WithMinTokensPerSecond(100000),
		infrastructure.WithWindowFloor(5*time.Second),
	)
	brief := themegendomain.NewBrief("A dark theme", "dark", false)
	_, err := svc.GenerateTheme(ctx, brief, themegendomain.EditionBlog, themegendomain.ThemeSources{})
	require.Error(t, err)
	assert.ErrorIs(t, err, context.Canceled)
	assert.False(t, errors.Is(err, themegendomain.ErrGenerationTimeout))
}
