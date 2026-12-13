package client_test

import (
	"encoding/json"
	"testing"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/stretchr/testify/assert"
)

func TestDataUsage(t *testing.T) {
	usage := client.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51}

	tests := []struct {
		name     string
		data     json.RawMessage
		expected client.TokenUsage
		wantOK   bool
	}{
		{
			name:     "success - usage in a generate data payload",
			data:     json.RawMessage(`{"project":{"name":"forum"},"validation":{"valid":true},"usage":{"promptTokens":11,"completionTokens":40,"reasoningTokens":9,"totalTokens":51}}`),
			expected: usage,
			wantOK:   true,
		},
		{
			name:     "success - payload without usage reports none",
			data:     json.RawMessage(`{"project":{"name":"forum"},"validation":{"valid":true}}`),
			expected: client.TokenUsage{},
			wantOK:   false,
		},
		{
			name:     "success - empty payload reports none",
			data:     nil,
			expected: client.TokenUsage{},
			wantOK:   false,
		},
		{
			name:     "success - undecodable payload reports none",
			data:     json.RawMessage(`{"usage":`),
			expected: client.TokenUsage{},
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := client.DataUsage(tt.data)
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.expected, got)
			assert.Equal(t, tt.expected.IsZero(), got.IsZero())
		})
	}
}

func TestJobErrorInfoUsage(t *testing.T) {
	usage := client.TokenUsage{PromptTokens: 13, CompletionTokens: 3072, ReasoningTokens: 3072, TotalTokens: 3085}

	tests := []struct {
		name     string
		info     *client.JobErrorInfo
		expected client.TokenUsage
		wantOK   bool
	}{
		{
			name: "success - usage in failed job error details",
			info: &client.JobErrorInfo{
				Status:  500,
				Code:    "output_budget_exhausted",
				Message: "The model used its output budget on reasoning",
				Details: json.RawMessage(`{"valid":false,"findings":[],"usage":{"promptTokens":13,"completionTokens":3072,"reasoningTokens":3072,"totalTokens":3085}}`),
			},
			expected: usage,
			wantOK:   true,
		},
		{
			name: "success - details without usage report none",
			info: &client.JobErrorInfo{
				Status:  500,
				Code:    "generation_failed",
				Details: json.RawMessage(`{"valid":false,"findings":[]}`),
			},
			expected: client.TokenUsage{},
			wantOK:   false,
		},
		{
			name:     "success - nil info reports none",
			info:     nil,
			expected: client.TokenUsage{},
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.info.Usage()
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestGenerationJobUsage(t *testing.T) {
	usage := client.TokenUsage{PromptTokens: 21, CompletionTokens: 1064, ReasoningTokens: 1033, TotalTokens: 1085}

	tests := []struct {
		name     string
		job      client.GenerationJob
		expected client.TokenUsage
		wantOK   bool
	}{
		{
			name: "success - usage in a succeeded job result",
			job: client.GenerationJob{
				Kind:   "module_generate",
				State:  "succeeded",
				Result: json.RawMessage(`{"project":{"name":"forum"},"usage":{"promptTokens":21,"completionTokens":1064,"reasoningTokens":1033,"totalTokens":1085}}`),
			},
			expected: usage,
			wantOK:   true,
		},
		{
			name:     "success - running job without a result reports none",
			job:      client.GenerationJob{Kind: "module_generate", State: "running"},
			expected: client.TokenUsage{},
			wantOK:   false,
		},
		{
			name: "success - failed job result carries no usage",
			job: client.GenerationJob{
				Kind:  "module_generate",
				State: "failed",
				Error: &client.JobErrorInfo{Status: 500, Code: "output_budget_exhausted", Message: "The model used its output budget on reasoning"},
			},
			expected: client.TokenUsage{},
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.job.Usage()
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.expected, got)
		})
	}
}

func TestAPIErrorUsage(t *testing.T) {
	usage := client.TokenUsage{PromptTokens: 13, CompletionTokens: 3072, ReasoningTokens: 3072, TotalTokens: 3085}

	tests := []struct {
		name     string
		err      *client.APIError
		expected client.TokenUsage
		wantOK   bool
	}{
		{
			name: "success - usage in failure details",
			err: &client.APIError{
				StatusCode: 500,
				Code:       "output_budget_exhausted",
				Message:    "The model used its output budget on reasoning",
				Details:    json.RawMessage(`{"valid":false,"findings":[],"usage":{"promptTokens":13,"completionTokens":3072,"reasoningTokens":3072,"totalTokens":3085}}`),
			},
			expected: usage,
			wantOK:   true,
		},
		{
			name: "success - details without usage report none",
			err: &client.APIError{
				StatusCode: 500,
				Code:       "generation_failed",
				Details:    json.RawMessage(`{"valid":false,"findings":[]}`),
			},
			expected: client.TokenUsage{},
			wantOK:   false,
		},
		{
			name:     "success - nil error reports none",
			err:      nil,
			expected: client.TokenUsage{},
			wantOK:   false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			got, ok := tt.err.Usage()
			assert.Equal(t, tt.wantOK, ok)
			assert.Equal(t, tt.expected, got)
		})
	}
}
