package infrastructure_test

import (
	"bufio"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/modules/assistant/agent"
	assistantinfra "github.com/aristorinjuang/lesstruct/modules/assistant/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type capturedRequest struct {
	Stream          bool   `json:"stream"`
	Model           string `json:"model"`
	ReasoningEffort string `json:"reasoning_effort"`
	MaxTokens       int    `json:"max_completion_tokens"`
}

func chatRequest() agent.Request {
	return agent.Request{
		System:   "You are helpful.",
		Messages: []agent.ChatMessage{{Role: "user", Content: "hi"}},
	}
}

func TestOpenAIStreamChunks(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		check   func(t *testing.T, result agent.StreamResult, deltas []string)
	}{
		{
			name: "success - streamed chunks with usage",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.Header().Set("Content-Type", "text/event-stream")
				_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"Hel\"}}]}\n\n")
				_, _ = fmt.Fprint(w, "data: not-json\n\n")
				_, _ = fmt.Fprint(w, "data: {\"choices\":[{\"delta\":{\"content\":\"lo\"}}],\"usage\":{\"prompt_tokens\":9,\"completion_tokens\":2,\"total_tokens\":11}}\n\n")
				_, _ = fmt.Fprint(w, "data: [DONE]\n\n")
			},
			check: func(t *testing.T, result agent.StreamResult, deltas []string) {
				assert.Equal(t, "Hello", result.Text)
				assert.Equal(t, 9, result.PromptTokens)
				assert.Equal(t, 2, result.CompletionTokens)
				assert.Equal(t, []string{"Hel", "lo"}, deltas)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			client := assistantinfra.NewOpenAIChatService(
				"test-key",
				server.URL,
				"test-model",
			)
			var deltas []string
			result, err := client.Stream(context.Background(), chatRequest(), func(delta string) error {
				deltas = append(deltas, delta)
				return nil
			})
			require.NoError(t, err)
			tt.check(t, result, deltas)
		})
	}
}

func TestOpenAIStreamFallbackAndDefaults(t *testing.T) {
	tests := []struct {
		name    string
		options []assistantinfra.Option
		check   func(t *testing.T, captured []capturedRequest)
	}{
		{
			name: "success - refuses streaming then remembers",
			check: func(t *testing.T, captured []capturedRequest) {
				require.Len(t, captured, 3)
				assert.True(t, captured[0].Stream)
				assert.False(t, captured[1].Stream)
				assert.False(t, captured[2].Stream)
				assert.Equal(t, "low", captured[0].ReasoningEffort)
				assert.Equal(t, 4096, captured[0].MaxTokens)
			},
		},
		{
			name:    "success - reasoning off omits the field",
			options: []assistantinfra.Option{assistantinfra.WithReasoningEffort("off")},
			check: func(t *testing.T, captured []capturedRequest) {
				require.NotEmpty(t, captured)
				assert.Equal(t, "", captured[0].ReasoningEffort)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured []capturedRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload capturedRequest
				_ = json.NewDecoder(r.Body).Decode(&payload)
				captured = append(captured, payload)
				if payload.Stream {
					w.WriteHeader(http.StatusBadRequest)
					_, _ = w.Write([]byte("streaming unsupported"))
					return
				}
				w.Header().Set("Content-Type", "application/json")
				_, _ = w.Write([]byte(`{"choices":[{"message":{"role":"assistant","content":"plain answer"}}],"usage":{"prompt_tokens":5,"completion_tokens":3,"total_tokens":8}}`))
			}))
			defer server.Close()
			client := assistantinfra.NewOpenAIChatService(
				"test-key",
				server.URL,
				"test-model",
				tt.options...,
			)
			result, err := client.Stream(context.Background(), chatRequest(), func(string) error { return nil })
			require.NoError(t, err)
			assert.Equal(t, "plain answer", result.Text)
			assert.Equal(t, 5, result.PromptTokens)
			// Second call must go straight to non-streaming.
			_, err = client.Stream(context.Background(), chatRequest(), func(string) error { return nil })
			require.NoError(t, err)
			tt.check(t, captured)
		})
	}
}

func TestOpenAIStreamUnrelatedBadRequest(t *testing.T) {
	tests := []struct {
		name string
		body string
	}{
		{
			name: "error - unrelated 400 does not fall back or disable streaming",
			body: `{"error":"unknown model"}`,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var captured []capturedRequest
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				var payload capturedRequest
				_ = json.NewDecoder(r.Body).Decode(&payload)
				captured = append(captured, payload)
				w.WriteHeader(http.StatusBadRequest)
				_, _ = w.Write([]byte(tt.body))
			}))
			defer server.Close()
			client := assistantinfra.NewOpenAIChatService("k", server.URL, "m")
			_, err := client.Stream(context.Background(), chatRequest(), func(string) error { return nil })
			require.Error(t, err)
			_, err = client.Stream(context.Background(), chatRequest(), func(string) error { return nil })
			require.Error(t, err)
			require.Len(t, captured, 2)
			assert.True(t, captured[0].Stream)
			assert.True(t, captured[1].Stream)
		})
	}
}

func TestOpenAIStreamErrors(t *testing.T) {
	tests := []struct {
		name    string
		handler http.HandlerFunc
		build   func(t *testing.T, server *httptest.Server) (*assistantinfra.OpenAIChatService, context.Context)
		wantErr string
	}{
		{
			name: "error - upstream 500",
			handler: func(w http.ResponseWriter, _ *http.Request) {
				w.WriteHeader(http.StatusInternalServerError)
				_, _ = w.Write([]byte("upstream broke"))
			},
			build: func(t *testing.T, server *httptest.Server) (*assistantinfra.OpenAIChatService, context.Context) {
				return assistantinfra.NewOpenAIChatService("k", server.URL, "m"), context.Background()
			},
			wantErr: "500",
		},
		{
			name: "error - cancelled context",
			handler: func(w http.ResponseWriter, r *http.Request) {
				<-r.Context().Done()
			},
			build: func(t *testing.T, server *httptest.Server) (*assistantinfra.OpenAIChatService, context.Context) {
				ctx, cancel := context.WithCancel(context.Background())
				cancel()
				return assistantinfra.NewOpenAIChatService("k", server.URL, "m"), ctx
			},
			wantErr: "context canceled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			server := httptest.NewServer(tt.handler)
			defer server.Close()
			client, ctx := tt.build(t, server)
			_, err := client.Stream(ctx, chatRequest(), func(string) error { return nil })
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestOpenAIChatServiceCallWindow(t *testing.T) {
	tests := []struct {
		name    string
		options []assistantinfra.Option
		wantMin time.Duration
	}{
		{
			name:    "success - floor applies at default budget",
			wantMin: 60 * time.Second,
		},
		{
			name:    "success - budget window wins when larger",
			options: []assistantinfra.Option{assistantinfra.WithMaxCompletionTokens(12000)},
			wantMin: 120 * time.Second,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			client := assistantinfra.NewOpenAIChatService("k", "", "m", tt.options...)
			assert.Equal(t, tt.wantMin, client.CallWindow())
		})
	}
}

// TestOpenAIAgainstFakeModel runs the real client against the fakemodel
// binary on a random port.
func TestOpenAIAgainstFakeModel(t *testing.T) {
	tests := []struct {
		name    string
		pattern string
		wantErr bool
	}{
		{
			name:    "success - streams one scripted answer",
			pattern: "make a theme",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			dir := t.TempDir()
			scenarioPath := filepath.Join(dir, "scenario.json")
			scenario := `{"pattern":"make a theme","answer":"Your theme is ready."}`
			require.NoError(t, os.WriteFile(scenarioPath, []byte(scenario), 0o600))

			ctx, cancel := context.WithTimeout(context.Background(), 90*time.Second)
			defer cancel()
			cmd := exec.CommandContext(ctx, "go", "run", "../testutil/fakemodel", "-scenario", scenarioPath, "-addr", "127.0.0.1:0")
			stdout, err := cmd.StdoutPipe()
			require.NoError(t, err)
			require.NoError(t, cmd.Start())
			defer func() { _ = cmd.Process.Kill() }()

			addr := ""
			scanner := bufio.NewScanner(stdout)
			if scanner.Scan() {
				line := scanner.Text()
				addr = strings.TrimSpace(strings.TrimPrefix(line, "listening on "))
			}
			require.NotEmpty(t, addr, "fakemodel did not announce an address")

			client := assistantinfra.NewOpenAIChatService("k", "http://"+addr, "m")
			var deltas []string
			result, err := client.Stream(context.Background(), agent.Request{
				Messages: []agent.ChatMessage{{Role: "user", Content: tt.pattern}},
			}, func(delta string) error {
				deltas = append(deltas, delta)
				return nil
			})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "Your theme is ready.", result.Text)
			assert.Equal(t, 3, result.PromptTokens)
			assert.NotEmpty(t, deltas)
		})
	}
}
