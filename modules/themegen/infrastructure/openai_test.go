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
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/modules/themegen/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestOpenAIThemeServiceGenerate(t *testing.T) {
	tests := []struct {
		name       string
		response   string
		statusCode int
		wantName   string
		wantFiles  map[string]string
		wantErr    bool
	}{
		{
			name:       "success - generates theme",
			response:   `{"choices":[{"message":{"content":"{\"name\":\"midnight-serif\",\"rationale\":\"Dark.\",\"files\":{\"static/base.css\":\":root{}\"}}"}}]}`,
			statusCode: http.StatusOK,
			wantName:   "midnight-serif",
			wantFiles:  map[string]string{"static/base.css": ":root{}"},
			wantErr:    false,
		},
		{
			name:       "success - keeps files verbatim for validation and repair",
			response:   `{"choices":[{"message":{"content":"{\"name\":\"airy-light\",\"rationale\":\"Light.\",\"files\":{\"static/base.css\":\":root{\\n  --color-bg: #fff;\\n}\"}}"}}]}`,
			statusCode: http.StatusOK,
			wantName:   "airy-light",
			wantFiles:  map[string]string{"static/base.css": ":root{\n  --color-bg: #fff;\n}"},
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
			svc := infrastructure.NewOpenAIThemeService("key", server.URL, "model")
			brief := themegendomain.NewBrief("A dark theme", "dark", false)
			theme, err := svc.GenerateTheme(context.Background(), brief, themegendomain.EditionBlog, themegendomain.ThemeSources{})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, theme.Name)
			assert.Equal(t, tt.wantFiles, theme.Files)
			var _ = json.RawMessage{}
		})
	}
}

func TestOpenAIThemeServiceRevise(t *testing.T) {
	validResponse := `{"choices":[{"message":{"content":"{\"name\":\"candle-shop\",\"rationale\":\"Smaller.\",\"files\":{\"static/base.css\":\":root{--x:1}\"}}"}}]}`
	malformed := `{"choices":[{"message":{"content":"not json"}}]}`

	tests := []struct {
		name      string
		responses []string
		wantName  string
		wantCalls int
		wantErr   bool
	}{
		{
			name:      "success - revises theme",
			responses: []string{validResponse},
			wantName:  "candle-shop",
			wantCalls: 1,
		},
		{
			name:      "success - malformed answer retried once",
			responses: []string{malformed, validResponse},
			wantName:  "candle-shop",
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
			svc := infrastructure.NewOpenAIThemeService("key", server.URL, "model")
			previous := themegendomain.NewTheme("candle-shop", themegendomain.EditionBlog, map[string]string{"static/base.css": ":root{}"}, "")
			brief := themegendomain.NewBrief("Revise candle-shop", "", false)
			theme, err := svc.ReviseTheme(context.Background(), brief, themegendomain.ThemeSources{}, previous, []string{"make the header smaller"})
			if tt.wantErr {
				require.Error(t, err)
				assert.Equal(t, tt.wantCalls, calls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, theme.Name)
			assert.Equal(t, tt.wantCalls, calls)
		})
	}
}

// chatRequestCapture records the reasoning fields of one chat request.
type chatRequestCapture struct {
	ReasoningEffort     *string `json:"reasoning_effort"`
	MaxCompletionTokens *int64  `json:"max_completion_tokens"`
	raw                 string
}

func TestOpenAIThemeServiceReasoningBudget(t *testing.T) {
	validResponse := `{"choices":[{"message":{"role":"assistant","content":"{\"name\":\"midnight-serif\",\"rationale\":\"Dark.\",\"files\":{\"static/base.css\":\":root{}\"}}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":11,"completion_tokens":40,"total_tokens":51,"completion_tokens_details":{"reasoning_tokens":9}}}`
	validWithoutTotal := `{"choices":[{"message":{"role":"assistant","content":"{\"name\":\"midnight-serif\",\"rationale\":\"Dark.\",\"files\":{\"static/base.css\":\":root{}\"}}"},"finish_reason":"stop"}],"usage":{"prompt_tokens":5,"completion_tokens":6,"completion_tokens_details":{"reasoning_tokens":6}}}`
	lengthEmpty := `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"length"}],"usage":{"prompt_tokens":10,"completion_tokens":1024,"total_tokens":1034,"completion_tokens_details":{"reasoning_tokens":1024}}}`
	lengthEmptyAgain := `{"choices":[{"message":{"role":"assistant","content":"  "},"finish_reason":"length"}],"usage":{"prompt_tokens":3,"completion_tokens":2048,"total_tokens":2051,"completion_tokens_details":{"reasoning_tokens":2048}}}`
	lengthJunk := `{"choices":[{"message":{"role":"assistant","content":"not json"},"finish_reason":"length"}],"usage":{"prompt_tokens":7,"completion_tokens":1024,"total_tokens":1031,"completion_tokens_details":{"reasoning_tokens":1000}}}`
	stopEmpty := `{"choices":[{"message":{"role":"assistant","content":""},"finish_reason":"stop"}],"usage":{"prompt_tokens":4,"completion_tokens":0,"total_tokens":4,"completion_tokens_details":{"reasoning_tokens":0}}}`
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
			wantName:       "midnight-serif",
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
			opts:           []infrastructure.Option{infrastructure.WithReasoningEffort("max"), infrastructure.WithMaxCompletionTokens(32768)},
			wantName:       "midnight-serif",
			wantEffort:     "max",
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
			wantName:       "midnight-serif",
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
			wantName:       "midnight-serif",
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
			wantName:       "midnight-serif",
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
			wantName:       "midnight-serif",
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
			wantName:       "midnight-serif",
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
		{
			name:           "error - empty completion without a length finish is a parse failure",
			responses:      []string{stopEmpty},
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
			svc := infrastructure.NewOpenAIThemeService("key", server.URL, "model", tt.opts...)
			brief := themegendomain.NewBrief("A dark theme", "dark", false)
			theme, err := svc.GenerateTheme(ctx, brief, themegendomain.EditionBlog, themegendomain.ThemeSources{})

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
					assert.ErrorIs(t, err, themegendomain.ErrOutputBudgetExhausted)
					assert.Contains(t, err.Error(), "the model used its output budget on reasoning")
					if tt.wantRetryFailed {
						assert.Contains(t, err.Error(), "retry with 2048 tokens failed")
					}
				} else {
					assert.ErrorIs(t, err, themegendomain.ErrGenerationFailed)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantName, theme.Name)
		})
	}
}

func TestOpenAIThemeServiceRepair(t *testing.T) {
	tests := []struct {
		name       string
		brief      themegendomain.Brief
		files      map[string]string
		problems   []string
		wantPrompt []string
		wantFiles  map[string]string
		wantErr    bool
	}{
		{
			name:       "success - repairs from readable files with the style hint",
			brief:      themegendomain.NewBrief("A dark theme", "dark", false),
			files:      map[string]string{"static/base.css": ":root{\n  --color-bg: #fff;\n}"},
			problems:   []string{"css-parse: static/base.css has unbalanced braces"},
			wantPrompt: []string{"Style preset: dark", "css-parse", "--color-bg"},
			wantFiles:  map[string]string{"static/base.css": ":root{\n  --color-bg: #111;\n}"},
			wantErr:    false,
		},
		{
			name:     "error - invalid envelope",
			brief:    themegendomain.NewBrief("A dark theme", "", false),
			files:    map[string]string{"static/base.css": ":root{}"},
			problems: []string{"css-parse: static/base.css has unbalanced braces"},
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotBody []byte
			response := `{"choices":[{"message":{"content":"not json"}}]}`
			if !tt.wantErr {
				envelopeJSON, err := json.Marshal(map[string]any{
					"name":      "midnight-serif",
					"rationale": "Repaired.",
					"files":     tt.wantFiles,
				})
				require.NoError(t, err)
				content, err := json.Marshal(string(envelopeJSON))
				require.NoError(t, err)
				response = `{"choices":[{"message":{"content":` + string(content) + `}}]}`
			}
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var err error
				gotBody, err = io.ReadAll(r.Body)
				require.NoError(t, err)
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()
			svc := infrastructure.NewOpenAIThemeService("key", server.URL, "model")
			theme := themegendomain.NewTheme("broken", themegendomain.EditionBlog, tt.files, "")
			repaired, err := svc.RepairTheme(context.Background(), tt.brief, themegendomain.ThemeSources{}, theme, tt.problems)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantFiles, repaired.Files)
			for _, want := range tt.wantPrompt {
				assert.Contains(t, string(gotBody), want)
			}
		})
	}
}
