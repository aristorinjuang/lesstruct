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
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/aristorinjuang/lesstruct/modules/modgen/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func moduleEnvelopeContent(name string) string {
	envelope, _ := json.Marshal(map[string]any{
		"name":      name,
		"surfaces":  []string{"routes"},
		"rationale": "R.",
		"files": map[string]string{
			"go.mod":    "module x",
			"module.go": "package forum",
			"README.md": "r",
		},
	})
	content, _ := json.Marshal(string(envelope))
	return string(content)
}

func TestOpenAIModuleServiceGenerate(t *testing.T) {
	tests := []struct {
		name       string
		response   string
		statusCode int
		wantName   string
		wantErr    bool
	}{
		{
			name:       "success - generates module",
			response:   `{"choices":[{"message":{"content":` + moduleEnvelopeContent("forum") + `}}]}`,
			statusCode: http.StatusOK,
			wantName:   "forum",
			wantErr:    false,
		},
		{
			name:       "error - invalid envelope",
			response:   `{"choices":[{"message":{"content":"not json"}}]}`,
			statusCode: http.StatusOK,
			wantErr:    true,
		},
		{
			name:       "error - service failure",
			response:   `{"error":"boom"}`,
			statusCode: http.StatusInternalServerError,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model")
			brief := modgendomain.NewBrief("A forum module", []string{"routes"})
			project, err := svc.GenerateProject(context.Background(), brief, modgendomain.ModuleSources{})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

func TestOpenAIModuleServiceRevise(t *testing.T) {
	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantCalls int
		wantErr   bool
	}{
		{
			name: "success - revises project",
			responses: []string{
				`{"choices":[{"message":{"content":` + moduleEnvelopeContent("forum") + `}}]}`,
			},
			wantName:  "forum",
			wantCalls: 1,
		},
		{
			name: "success - malformed answer retried once",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":` + moduleEnvelopeContent("forum") + `}}]}`,
			},
			wantName:  "forum",
			wantCalls: 2,
		},
		{
			name: "error - malformed twice fails",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":"still not json"}}]}`,
				`{"choices":[{"message":{"content":"still not json"}}]}`,
			},
			wantCalls: 3,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				index := calls
				if index >= len(tt.responses) {
					index = len(tt.responses) - 1
				}
				calls++
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.responses[index]))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model")
			previous := modgendomain.NewProject("forum", []string{"routes"}, map[string]string{"module.go": "package forum"}, "")
			brief := modgendomain.NewBrief("Revise forum", []string{"routes"})
			project, err := svc.ReviseProject(context.Background(), brief, modgendomain.ModuleSources{}, previous, []string{"add a health route"})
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

func TestOpenAIModuleServiceGenerateRetrial(t *testing.T) {
	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantErr   bool
	}{
		{
			name: "success - malformed then repaired",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":` + moduleEnvelopeContent("forum") + `}}]}`,
			},
			wantName: "forum",
			wantErr:  false,
		},
		{
			name: "error - malformed twice",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":"still not json"}}]}`,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.responses[calls]))
				if calls < len(tt.responses)-1 {
					calls++
				}
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model")
			brief := modgendomain.NewBrief("A forum module", nil)
			project, err := svc.GenerateProject(context.Background(), brief, modgendomain.ModuleSources{})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

func TestOpenAIModuleServiceRepairRetrial(t *testing.T) {
	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantErr   bool
	}{
		{
			name: "success - malformed repair re-asked once",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":` + moduleEnvelopeContent("fixed") + `}}]}`,
			},
			wantName: "fixed",
			wantErr:  false,
		},
		{
			name: "error - malformed twice",
			responses: []string{
				`{"choices":[{"message":{"content":"not json"}}]}`,
				`{"choices":[{"message":{"content":"still not json"}}]}`,
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			calls := 0
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(tt.responses[calls]))
				if calls < len(tt.responses)-1 {
					calls++
				}
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model")
			brief := modgendomain.NewBrief("A forum module", nil)
			project, err := svc.RepairProject(context.Background(), brief, modgendomain.ModuleSources{}, modgendomain.Project{}, []string{"fix it"})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
			assert.Equal(t, 2, calls+1)
		})
	}
}

// chatRequestCapture records the reasoning fields of one chat request.
type chatRequestCapture struct {
	ReasoningEffort     *string `json:"reasoning_effort"`
	MaxCompletionTokens *int64  `json:"max_completion_tokens"`
	raw                 string
}

func TestOpenAIModuleServiceReasoningBudget(t *testing.T) {
	validResponse := `{"choices":[{"message":{"role":"assistant","content":` + moduleEnvelopeContent("forum") + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":40,"total_tokens":51,"completion_tokens_details":{"reasoning_tokens":9}}}`
	validWithoutTotal := `{"choices":[{"message":{"role":"assistant","content":` + moduleEnvelopeContent("forum") + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":6,"completion_tokens_details":{"reasoning_tokens":6}}}`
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
			wantName:       "forum",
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
			opts:           []infrastructure.Option{infrastructure.WithReasoningEffort("xhigh"), infrastructure.WithMaxCompletionTokens(32768)},
			wantName:       "forum",
			wantEffort:     "xhigh",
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
			wantName:       "forum",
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
			wantName:       "forum",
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
			wantName:       "forum",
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
			wantName:       "forum",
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
			wantName:       "forum",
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
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model", tt.opts...)
			brief := modgendomain.NewBrief("A forum module", nil)
			project, err := svc.GenerateProject(ctx, brief, modgendomain.ModuleSources{})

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
					assert.ErrorIs(t, err, modgendomain.ErrOutputBudgetExhausted)
					assert.Contains(t, err.Error(), "the model used its output budget on reasoning")
					if tt.wantRetryFailed {
						assert.Contains(t, err.Error(), "retry with 2048 tokens failed")
					}
				} else {
					assert.ErrorIs(t, err, modgendomain.ErrGenerationFailed)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}

func TestOpenAIModuleServiceRepair(t *testing.T) {
	tests := []struct {
		name       string
		response   string
		statusCode int
		wantName   string
		wantErr    bool
	}{
		{
			name:       "success - repairs module",
			response:   `{"choices":[{"message":{"content":` + moduleEnvelopeContent("fixed") + `}}]}`,
			statusCode: http.StatusOK,
			wantName:   "fixed",
			wantErr:    false,
		},
		{
			name:       "error - repair malformed",
			response:   `{"choices":[{"message":{"content":"not json"}}]}`,
			statusCode: http.StatusOK,
			wantErr:    true,
		},
		{
			name:       "error - service failure",
			response:   `{"error":"boom"}`,
			statusCode: http.StatusInternalServerError,
			wantErr:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(tt.statusCode)
				_, _ = w.Write([]byte(tt.response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIModuleService("key", server.URL, "model")
			brief := modgendomain.NewBrief("A forum module", nil)
			project, err := svc.RepairProject(context.Background(), brief, modgendomain.ModuleSources{}, modgendomain.Project{}, []string{"fix it"})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, project.Name)
		})
	}
}
