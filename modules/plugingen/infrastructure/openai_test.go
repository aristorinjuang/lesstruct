package infrastructure_test

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIPluginServiceGenerate(t *testing.T) {
	tests := []struct {
		name       string
		response   string
		statusCode int
		wantName   string
		wantErr    bool
	}{
		{
			name:       "success - generates project",
			response:   `{"choices":[{"message":{"content":"{\"name\":\"my-plugin\",\"language\":\"go\",\"hooks\":[\"before_save\"],\"rationale\":\"R.\",\"files\":{\"main.go\":\"package main\\nfunc main() {}\",\"go.mod\":\"module x\"}}"}}]}`,
			statusCode: http.StatusOK,
			wantName:   "my-plugin",
			wantErr:    false,
		},
		{
			name:       "error - invalid envelope",
			response:   `{"choices":[{"message":{"content":"not json"}}]}`,
			statusCode: http.StatusOK,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIPluginService("key", server.URL, "model")
			brief := plugingendomain.NewBrief("A plugin", "go", []string{"before_save"}, nil)
			project, err := svc.GenerateProject(context.Background(), brief, plugingendomain.PluginSources{})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

func TestOpenAIPluginServiceRevise(t *testing.T) {
	validResponse := `{"choices":[{"message":{"content":"{\"name\":\"my-plugin\",\"language\":\"go\",\"hooks\":[\"before_save\"],\"rationale\":\"R.\",\"files\":{\"main.go\":\"package main\\nfunc main() {}\",\"go.mod\":\"module x\"}}"}}]}`
	malformed := `{"choices":[{"message":{"content":"not json"}}]}`

	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantCalls int
		wantErr   bool
	}{
		{
			name:      "success - revises project",
			responses: []string{validResponse},
			wantName:  "my-plugin",
			wantCalls: 1,
		},
		{
			name:      "success - malformed answer retried once",
			responses: []string{malformed, validResponse},
			wantName:  "my-plugin",
			wantCalls: 2,
		},
		{
			name:      "error - malformed twice fails",
			responses: []string{malformed, malformed},
			wantCalls: 2,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				mu.Lock()
				index := calls
				calls++
				mu.Unlock()
				if index >= len(tt.responses) {
					index = len(tt.responses) - 1
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(tt.responses[index]))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIPluginService("key", server.URL, "model")
			previous := plugingendomain.NewProject("my-plugin", "go", []string{"before_save"}, nil, map[string]string{"main.go": "package main\nfunc main() {}", "go.mod": "module x"}, "")
			brief := plugingendomain.NewBrief("Revise my-plugin", "go", []string{"before_save"}, nil)
			project, err := svc.ReviseProject(context.Background(), brief, plugingendomain.PluginSources{}, previous, []string{"shorter log"})
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, tt.wantCalls, calls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
			assert.Equal(t, tt.wantCalls, calls)
		})
	}
}

func TestOpenAIPluginServiceGenerateRetrial(t *testing.T) {
	envelopeJSON, err := json.Marshal(map[string]any{
		"name":      "my-plugin",
		"language":  "go",
		"hooks":     []string{"before_save"},
		"rationale": "R.",
		"files": map[string]string{
			"main.go": "package main\nfunc main() {}",
			"go.mod":  "module x",
		},
	})
	require.NoError(t, err)
	content, err := json.Marshal(string(envelopeJSON))
	require.NoError(t, err)
	goodResponse := `{"choices":[{"message":{"content":` + string(content) + `}}]}`
	badResponse := `{"choices":[{"message":{"content":"not json"}}]}`

	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantCalls int
		wantErr   bool
	}{
		{
			name:      "success - malformed response re-asked once",
			responses: []string{badResponse, goodResponse},
			wantName:  "my-plugin",
			wantCalls: 2,
			wantErr:   false,
		},
		{
			name:      "error - malformed response twice",
			responses: []string{badResponse, badResponse},
			wantCalls: 2,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var calls int
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				response := badResponse
				if calls < len(tt.responses) {
					response = tt.responses[calls]
				}
				calls++
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIPluginService("key", server.URL, "model")
			brief := plugingendomain.NewBrief("A plugin", "go", []string{"before_save"}, nil)
			project, err := svc.GenerateProject(context.Background(), brief, plugingendomain.PluginSources{})
			assert.Equal(t, tt.wantCalls, calls)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

// chatRequestCapture records the reasoning fields of one chat request.
type chatRequestCapture struct {
	ReasoningEffort     *string `json:"reasoning_effort"`
	MaxCompletionTokens *int64  `json:"max_completion_tokens"`
	raw                 string
}

func TestOpenAIPluginServiceReasoningBudget(t *testing.T) {
	envelopeJSON, err := json.Marshal(map[string]any{
		"name":      "my-plugin",
		"language":  "go",
		"hooks":     []string{"before_save"},
		"rationale": "R.",
		"files": map[string]string{
			"main.go": "package main\nfunc main() {}",
			"go.mod":  "module x",
		},
	})
	require.NoError(t, err)
	content, err := json.Marshal(string(envelopeJSON))
	require.NoError(t, err)

	validResponse := `{"choices":[{"message":{"role":"assistant","content":` + string(content) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":40,"total_tokens":51,"completion_tokens_details":{"reasoning_tokens":9}}}`
	validWithoutTotal := `{"choices":[{"message":{"role":"assistant","content":` + string(content) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":6,"completion_tokens_details":{"reasoning_tokens":6}}}`
	lengthEmpty := `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":1024,"total_tokens":1034,"completion_tokens_details":{"reasoning_tokens":1024}}}`
	lengthEmptyAgain := `{"choices":[{"message":{"role":"assistant","content":"  "},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":2048,"total_tokens":2051,"completion_tokens_details":{"reasoning_tokens":2048}}}`
	lengthJunk := `{"choices":[{"message":{"role":"assistant","content":"not json"},"finish_reason":"length"}],"usage":{"prompt_tokens":7,"completion_tokens":1024,"total_tokens":1031,"completion_tokens_details":{"reasoning_tokens":1000}}}`
	maxTokensEmpty := `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"max_tokens"}],"usage":{"prompt_tokens":6,"completion_tokens":512,"total_tokens":518,"completion_tokens_details":{"reasoning_tokens":512}}}`
	refusalResponse := `{"choices":[{"message":{"role":"assistant","content":"","refusal":"I cannot help with that."},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":0,"total_tokens":4,"completion_tokens_details":{"reasoning_tokens":0}}}`
	retryFailure := `{"error":"max_completion_tokens too large"}`

	tests := []struct {
		name            string
		responses       []string
		statuses        []int
		opts            []infrastructure.Option
		wantName        string
		wantEffort      string
		wantEffortSeen  bool
		wantBudgets     []int64
		wantUsage       jobs.TokenUsage
		wantBudgetErr   bool
		wantRetryFailed bool
		wantErr         bool
	}{
		{
			name:           "success - defaults send low effort with a 65536 budget and report usage",
			responses:      []string{validResponse},
			opts:           nil,
			wantName:       "my-plugin",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{65536},
			wantUsage:      jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "success - configured effort and budget ride the request",
			responses:      []string{validWithoutTotal},
			opts:           []infrastructure.Option{infrastructure.WithReasoningEffort("minimal"), infrastructure.WithMaxCompletionTokens(32768)},
			wantName:       "my-plugin",
			wantEffort:     "minimal",
			wantEffortSeen: true,
			wantBudgets:    []int64{32768},
			wantUsage:      jobs.TokenUsage{PromptTokens: 5, CompletionTokens: 6, ReasoningTokens: 6, TotalTokens: 11},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "success - off omits the reasoning effort field",
			responses:      []string{validResponse},
			opts:           []infrastructure.Option{infrastructure.WithReasoningEffort("off")},
			wantName:       "my-plugin",
			wantEffort:     "",
			wantEffortSeen: false,
			wantBudgets:    []int64{65536},
			wantUsage:      jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "success - length-truncated empty completion retries with a doubled budget",
			responses:      []string{lengthEmpty, validResponse},
			opts:           []infrastructure.Option{infrastructure.WithMaxCompletionTokens(1024)},
			wantName:       "my-plugin",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{1024, 2048},
			wantUsage:      jobs.TokenUsage{PromptTokens: 21, CompletionTokens: 1064, ReasoningTokens: 1033, TotalTokens: 1085},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "error - length-truncated empty completion twice exhausts the output budget",
			responses:      []string{lengthEmpty, lengthEmptyAgain},
			opts:           []infrastructure.Option{infrastructure.WithMaxCompletionTokens(1024)},
			wantName:       "",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{1024, 2048},
			wantUsage:      jobs.TokenUsage{PromptTokens: 13, CompletionTokens: 3072, ReasoningTokens: 3072, TotalTokens: 3085},
			wantBudgetErr:  true,
			wantErr:        true,
		},
		{
			name:            "error - retry failure keeps the output budget cause",
			responses:       []string{lengthEmpty, retryFailure},
			statuses:        []int{http.StatusOK, http.StatusBadRequest},
			opts:            []infrastructure.Option{infrastructure.WithMaxCompletionTokens(1024)},
			wantName:        "",
			wantEffort:      "low",
			wantEffortSeen:  true,
			wantBudgets:     []int64{1024, 2048},
			wantUsage:       jobs.TokenUsage{PromptTokens: 10, CompletionTokens: 1024, ReasoningTokens: 1024, TotalTokens: 1034},
			wantBudgetErr:   true,
			wantRetryFailed: true,
			wantErr:         true,
		},
		{
			name:           "success - length-truncated content retries with a doubled budget",
			responses:      []string{lengthJunk, validResponse},
			opts:           nil,
			wantName:       "my-plugin",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{65536, 131072},
			wantUsage:      jobs.TokenUsage{PromptTokens: 18, CompletionTokens: 1064, ReasoningTokens: 1009, TotalTokens: 1082},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "success - max_tokens-truncated empty completion retries with a doubled budget",
			responses:      []string{maxTokensEmpty, validResponse},
			opts:           []infrastructure.Option{infrastructure.WithMaxCompletionTokens(1024)},
			wantName:       "my-plugin",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{1024, 2048},
			wantUsage:      jobs.TokenUsage{PromptTokens: 17, CompletionTokens: 552, ReasoningTokens: 521, TotalTokens: 569},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "success - none omits the reasoning effort field",
			responses:      []string{validResponse},
			opts:           []infrastructure.Option{infrastructure.WithReasoningEffort("none")},
			wantName:       "my-plugin",
			wantEffort:     "",
			wantEffortSeen: false,
			wantBudgets:    []int64{65536},
			wantUsage:      jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51},
			wantBudgetErr:  false,
			wantErr:        false,
		},
		{
			name:           "error - refusal returns a generation failure without a retry",
			responses:      []string{refusalResponse},
			opts:           nil,
			wantName:       "",
			wantEffort:     "low",
			wantEffortSeen: true,
			wantBudgets:    []int64{65536},
			wantUsage:      jobs.TokenUsage{PromptTokens: 4, CompletionTokens: 0, ReasoningTokens: 0, TotalTokens: 4},
			wantBudgetErr:  false,
			wantErr:        true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var mu sync.Mutex
			var captured []chatRequestCapture
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				var capture chatRequestCapture
				capture.raw = string(body)
				require.NoError(t, json.Unmarshal(body, &capture))
				mu.Lock()
				captured = append(captured, capture)
				index := len(captured) - 1
				mu.Unlock()
				if index >= len(tt.responses) {
					index = len(tt.responses) - 1
				}
				statusCode := http.StatusOK
				if index < len(tt.statuses) {
					statusCode = tt.statuses[index]
				}
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(statusCode)
				_, _ = w.Write([]byte(tt.responses[index]))
			}))
			defer server.Close()

			recorder := jobs.NewUsageRecorder()
			ctx := jobs.WithUsageRecorder(context.Background(), recorder)
			svc := infrastructure.NewOpenAIPluginService("key", server.URL, "model", tt.opts...)
			brief := plugingendomain.NewBrief("A plugin", "go", []string{"before_save"}, nil)
			project, err := svc.GenerateProject(ctx, brief, plugingendomain.PluginSources{})

			mu.Lock()
			gotBudgets := make([]int64, 0, len(captured))
			for _, capture := range captured {
				require.NotNil(t, capture.MaxCompletionTokens)
				gotBudgets = append(gotBudgets, *capture.MaxCompletionTokens)
				if tt.wantEffortSeen {
					require.NotNil(t, capture.ReasoningEffort)
					assert.Equal(t, tt.wantEffort, *capture.ReasoningEffort)
				} else {
					assert.NotContains(t, capture.raw, "reasoning_effort")
				}
			}
			mu.Unlock()

			assert.Equal(t, tt.wantBudgets, gotBudgets)
			assert.Equal(t, tt.wantUsage, recorder.Usage())
			if tt.wantErr {
				require.Error(t, err)
				if tt.wantBudgetErr {
					assert.ErrorIs(t, err, plugingendomain.ErrOutputBudgetExhausted)
					assert.Contains(t, err.Error(), "the model used its output budget on reasoning")
					if tt.wantRetryFailed {
						assert.Contains(t, err.Error(), "retry with 2048 tokens failed")
					}
				} else {
					assert.ErrorIs(t, err, plugingendomain.ErrGenerationFailed)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

func TestOpenAIPluginServiceRepair(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - repairs",
			wantErr: false,
		},
		{
			name:    "error - invalid envelope",
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			response := `{"choices":[{"message":{"content":"not json"}}]}`
			if !tt.wantErr {
				envelopeJSON, err := json.Marshal(map[string]any{
					"name":      "my-plugin",
					"language":  "go",
					"hooks":     []string{"before_save"},
					"rationale": "R.",
					"files": map[string]string{
						"main.go": "package main\nfunc main() {}",
						"go.mod":  "module x",
					},
				})
				require.NoError(t, err)
				content, err := json.Marshal(string(envelopeJSON))
				require.NoError(t, err)
				response = `{"choices":[{"message":{"content":` + string(content) + `}}]}`
			}
			var gotBody []byte
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				gotBody, err = io.ReadAll(r.Body)
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIPluginService("key", server.URL, "model")
			brief := plugingendomain.NewBrief("A plugin", "go", []string{"before_save"}, nil)
			project := plugingendomain.NewProject(
				"broken",
				"go",
				[]string{"before_save"},
				nil,
				map[string]string{"main.go": "package main\nfunc main() {}", "go.mod": "module x"},
				"",
			)
			repaired, err := svc.RepairProject(context.Background(), brief, plugingendomain.PluginSources{}, project, []string{"go-hook: missing"})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "my-plugin", repaired.Name)
			assert.Contains(t, string(gotBody), "go-hook")
		})
	}
}

func TestPrompts(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - prompts build",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			sources := plugingendomain.NewPluginSources("contract", "examples")
			system := infrastructure.BuildSystemPrompt(sources)
			assert.Contains(t, system, "WASM")
			brief := plugingendomain.NewBrief("desc", "go", []string{"before_save"}, []string{"log_info"})
			user := infrastructure.BuildUserPrompt(brief)
			assert.Contains(t, user, "before_save")
			repair := infrastructure.BuildRepairPrompt(brief, map[string]string{"main.go": "x"}, []string{"problem"})
			assert.Contains(t, repair, "problem")
			assert.Equal(t, false, tt.wantErr)
		})
	}
}
