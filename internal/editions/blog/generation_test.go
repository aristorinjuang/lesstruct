package blog

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/internal/config"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// generationRequestCapture records the reasoning fields of one provider
// request the wired generation services make.
type generationRequestCapture struct {
	ReasoningEffort     *string `json:"reasoning_effort"`
	MaxCompletionTokens *int64  `json:"max_completion_tokens"`
}

func chatEnvelopeResponse(t *testing.T, envelope map[string]any) string {
	t.Helper()
	envelopeJSON, err := json.Marshal(envelope)
	require.NoError(t, err)
	content, err := json.Marshal(string(envelopeJSON))
	require.NoError(t, err)
	return `{"choices":[{"message":{"role":"assistant","content":` + string(content) + `},"finish_reason":"stop"}],"usage":{"prompt_tokens":3,"completion_tokens":4,"total_tokens":7}}`
}

func TestGenerationWiring(t *testing.T) {
	tests := []struct {
		name           string
		kind           string
		effort         string
		tokens         int
		wantEffort     string
		wantEffortSeen bool
		wantTokens     int64
		wantErr        bool
	}{
		{
			name:           "success - theme wiring sends the configured effort and budget",
			kind:           "theme",
			effort:         "high",
			tokens:         32768,
			wantEffort:     "high",
			wantEffortSeen: true,
			wantTokens:     32768,
			wantErr:        false,
		},
		{
			name:           "success - plugin wiring defaults to low effort with a 65536 budget",
			kind:           "plugin",
			effort:         "",
			tokens:         0,
			wantEffort:     "low",
			wantEffortSeen: true,
			wantTokens:     65536,
			wantErr:        false,
		},
		{
			name:           "success - module wiring sends the configured budget with off omitted",
			kind:           "module",
			effort:         "off",
			tokens:         1024,
			wantEffort:     "",
			wantEffortSeen: false,
			wantTokens:     1024,
			wantErr:        false,
		},
		{
			name:           "success - module wiring omits the field for none",
			kind:           "module",
			effort:         "none",
			tokens:         2048,
			wantEffort:     "",
			wantEffortSeen: false,
			wantTokens:     2048,
			wantErr:        false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var response string
			switch tt.kind {
			case "theme":
				response = chatEnvelopeResponse(t, map[string]any{
					"name":      "midnight-serif",
					"rationale": "Dark.",
					"files":     map[string]string{"static/base.css": ":root{}"},
				})
			case "plugin":
				response = chatEnvelopeResponse(t, map[string]any{
					"name":      "my-plugin",
					"language":  "go",
					"hooks":     []string{"before_save"},
					"rationale": "R.",
					"files": map[string]string{
						"main.go": "package main\nfunc main() {}",
						"go.mod":  "module x",
					},
				})
			default:
				response = chatEnvelopeResponse(t, map[string]any{
					"name":      "forum",
					"surfaces":  []string{"routes"},
					"rationale": "R.",
					"files": map[string]string{
						"go.mod":    "module x",
						"module.go": "package forum",
						"README.md": "r",
					},
				})
			}

			var mu sync.Mutex
			var captured []generationRequestCapture
			server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				body, err := io.ReadAll(r.Body)
				require.NoError(t, err)
				require.NotContains(t, string(body), `"reasoning_effort":null`)
				var capture generationRequestCapture
				require.NoError(t, json.Unmarshal(body, &capture))
				mu.Lock()
				captured = append(captured, capture)
				mu.Unlock()
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusOK)
				_, _ = w.Write([]byte(response))
			}))
			defer server.Close()

			cfg := &config.Config{AITextGenerationAPIKey: "key"}
			var err error
			switch tt.kind {
			case "theme":
				cfg.AIThemGenBaseURL = server.URL
				cfg.AIThemGenReasoningEffort = tt.effort
				cfg.AIThemGenMaxCompletionTokens = tt.tokens
				svc := newThemeGeneration(cfg)
				require.NotNil(t, svc)
				_, err = svc.GenerateTheme(context.Background(), themegendomain.NewBrief("A dark theme", "dark", false), themegendomain.EditionBlog, themegendomain.ThemeSources{})
			case "plugin":
				cfg.AIPlugGenBaseURL = server.URL
				cfg.AIPlugGenReasoningEffort = tt.effort
				cfg.AIPlugGenMaxCompletionTokens = tt.tokens
				svc := newPluginGeneration(cfg)
				require.NotNil(t, svc)
				_, err = svc.GenerateProject(context.Background(), plugingendomain.NewBrief("A plugin", "go", []string{"before_save"}, nil), plugingendomain.PluginSources{})
			default:
				cfg.AIModGenBaseURL = server.URL
				cfg.AIModGenReasoningEffort = tt.effort
				cfg.AIModGenMaxCompletionTokens = tt.tokens
				svc := newModuleGeneration(cfg)
				require.NotNil(t, svc)
				_, err = svc.GenerateProject(context.Background(), modgendomain.NewBrief("A forum module", nil), modgendomain.ModuleSources{})
			}

			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			mu.Lock()
			defer mu.Unlock()
			require.Len(t, captured, 1)
			require.NotNil(t, captured[0].MaxCompletionTokens)
			assert.Equal(t, tt.wantTokens, *captured[0].MaxCompletionTokens)
			if tt.wantEffortSeen {
				require.NotNil(t, captured[0].ReasoningEffort)
				assert.Equal(t, tt.wantEffort, *captured[0].ReasoningEffort)
			} else {
				assert.Nil(t, captured[0].ReasoningEffort)
			}
		})
	}
}

// TestGenerationBudgetWiring pins the token-budget -> job-budget chain:
// the config token budget reaches the OpenAI adapter, whose derived
// GenerationBudget the domain service delegates (the handler side is
// covered in each generator's api timeout tests).
func TestGenerationBudgetWiring(t *testing.T) {
	tests := []struct {
		name     string
		kind     string
		tokens   int
		expected time.Duration
		wantErr  bool
	}{
		{
			name:     "success - theme default tokens budget three rounds",
			kind:     "theme",
			tokens:   0,
			expected: 5895 * time.Second,
			wantErr:  false,
		},
		{
			name:     "success - theme configured tokens budget three rounds at the floor",
			kind:     "theme",
			tokens:   1024,
			expected: 360 * time.Second,
			wantErr:  false,
		},
		{
			name:     "success - plugin default tokens budget four rounds",
			kind:     "plugin",
			tokens:   0,
			expected: 7860 * time.Second,
			wantErr:  false,
		},
		{
			name:     "success - plugin configured tokens budget four rounds at the floor",
			kind:     "plugin",
			tokens:   1024,
			expected: 480 * time.Second,
			wantErr:  false,
		},
		{
			name:     "success - module default tokens budget seven rounds",
			kind:     "module",
			tokens:   0,
			expected: 13755 * time.Second,
			wantErr:  false,
		},
		{
			name:     "success - module configured tokens budget seven rounds at the floor",
			kind:     "module",
			tokens:   1024,
			expected: 840 * time.Second,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			cfg := &config.Config{AITextGenerationAPIKey: "key"}
			var budget time.Duration
			switch tt.kind {
			case "theme":
				cfg.AIThemGenMaxCompletionTokens = tt.tokens
				gen := newThemeGeneration(cfg)
				require.NotNil(t, gen)
				budget = themegendomain.NewService(gen, nil, nil, nil, themegendomain.EditionBlog).GenerationBudget()
			case "plugin":
				cfg.AIPlugGenMaxCompletionTokens = tt.tokens
				gen := newPluginGeneration(cfg)
				require.NotNil(t, gen)
				budget = plugingendomain.NewService(gen, nil, nil, nil).GenerationBudget()
			default:
				cfg.AIModGenMaxCompletionTokens = tt.tokens
				gen := newModuleGeneration(cfg)
				require.NotNil(t, gen)
				budget = modgendomain.NewService(gen, nil, nil, nil).GenerationBudget()
			}
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, budget)
		})
	}
}
