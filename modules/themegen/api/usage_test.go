package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/themegen/api"
	apimocks "github.com/aristorinjuang/lesstruct/modules/themegen/api/mocks"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// captureStderr runs fn with os.Stderr redirected to a pipe and returns
// what was written.
func captureStderr(t *testing.T, fn func()) string {
	t.Helper()
	original := os.Stderr
	reader, writer, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = writer
	fn()
	require.NoError(t, writer.Close())
	os.Stderr = original
	output, err := io.ReadAll(reader)
	require.NoError(t, err)
	return string(output)
}

func TestThemGenHandlerNilLoggerFallsBackToStderr(t *testing.T) {
	tests := []struct {
		name    string
		wantLog string
		wantErr bool
	}{
		{
			name:    "error - nil logger still logs the failure to stderr",
			wantLog: "Failed to generate theme:",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := apimocks.NewMockThemeService(t)
			svc.EXPECT().Generate(mockAny(), mockAny(), mockAny()).
				Return(themegendomain.Theme{}, themegendomain.NewValidationReport(false, nil), themegendomain.ErrGenerationFailed).
				Once()
			payload, err := json.Marshal(map[string]any{"description": "A dark editorial theme"})
			require.NoError(t, err)
			req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/themegen/generate", bytes.NewReader(payload)))
			rec := httptest.NewRecorder()
			output := captureStderr(t, func() {
				h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil)
				h.Generate(rec, req)
			})
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, http.StatusInternalServerError, rec.Code)
			assert.Contains(t, output, tt.wantLog)
		})
	}
}

func TestThemGenHandlerUsageWait(t *testing.T) {
	successUsage := jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51}
	budgetUsage := jobs.TokenUsage{PromptTokens: 13, CompletionTokens: 3072, ReasoningTokens: 3072, TotalTokens: 3085}
	budgetErr := fmt.Errorf("%w: the model used its output budget on reasoning", themegendomain.ErrOutputBudgetExhausted)

	tests := []struct {
		name        string
		serviceErr  error
		usage       jobs.TokenUsage
		wantCode    int
		wantUsage   *jobs.TokenUsage
		wantErrCode string
		wantMessage string
		wantErr     bool
	}{
		{
			name:        "success - usage rides the 200 data object",
			serviceErr:  nil,
			usage:       successUsage,
			wantCode:    http.StatusOK,
			wantUsage:   &successUsage,
			wantErrCode: "",
			wantMessage: "",
			wantErr:     false,
		},
		{
			name:        "success - no reported usage means no usage key",
			serviceErr:  nil,
			usage:       jobs.TokenUsage{},
			wantCode:    http.StatusOK,
			wantUsage:   nil,
			wantErrCode: "",
			wantMessage: "",
			wantErr:     false,
		},
		{
			name:        "error - output budget exhausted reports code, message, and usage in details",
			serviceErr:  budgetErr,
			usage:       budgetUsage,
			wantCode:    http.StatusInternalServerError,
			wantUsage:   &budgetUsage,
			wantErrCode: "output_budget_exhausted",
			wantMessage: "The model used its output budget on reasoning",
			wantErr:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := apimocks.NewMockThemeService(t)
			returned := testTheme()
			report := themegendomain.NewValidationReport(true, nil)
			if tt.serviceErr != nil {
				returned = themegendomain.Theme{}
				report = themegendomain.NewValidationReport(false, nil)
			}
			svc.EXPECT().Generate(mockAny(), mockAny(), mockAny()).
				Run(func(ctx context.Context, _ themegendomain.Brief, _ themegendomain.Edition) {
					jobs.ReportUsage(ctx, tt.usage)
				}).
				Return(returned, report, tt.serviceErr).
				Once()
			h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil)

			payload, err := json.Marshal(map[string]any{"description": "A dark editorial theme"})
			require.NoError(t, err)
			req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/themegen/generate", bytes.NewReader(payload)))
			rec := httptest.NewRecorder()
			h.Generate(rec, req)

			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.wantCode, rec.Code)

			var env struct {
				Data struct {
					Usage *jobs.TokenUsage `json:"usage"`
				} `json:"data"`
				Error *struct {
					Code    string `json:"code"`
					Message string `json:"message"`
					Details *struct {
						Usage *jobs.TokenUsage `json:"usage"`
					} `json:"details"`
				} `json:"error"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))

			if tt.wantErrCode != "" {
				require.NotNil(t, env.Error)
				assert.Equal(t, tt.wantErrCode, env.Error.Code)
				assert.Equal(t, tt.wantMessage, env.Error.Message)
				require.NotNil(t, env.Error.Details)
				assert.Equal(t, tt.wantUsage, env.Error.Details.Usage)
				return
			}
			require.Nil(t, env.Error)
			assert.Equal(t, tt.wantUsage, env.Data.Usage)
		})
	}
}

func TestThemGenHandlerUsageAsync(t *testing.T) {
	successUsage := jobs.TokenUsage{PromptTokens: 11, CompletionTokens: 40, ReasoningTokens: 9, TotalTokens: 51}
	budgetUsage := jobs.TokenUsage{PromptTokens: 13, CompletionTokens: 3072, ReasoningTokens: 3072, TotalTokens: 3085}
	budgetErr := fmt.Errorf("%w: the model used its output budget on reasoning", themegendomain.ErrOutputBudgetExhausted)

	tests := []struct {
		name        string
		serviceErr  error
		usage       jobs.TokenUsage
		wantState   jobs.State
		wantUsage   *jobs.TokenUsage
		wantErrCode string
		wantErr     bool
	}{
		{
			name:        "success - job result carries the usage",
			serviceErr:  nil,
			usage:       successUsage,
			wantState:   jobs.StateSucceeded,
			wantUsage:   &successUsage,
			wantErrCode: "",
			wantErr:     false,
		},
		{
			name:        "error - failed job error details carry the usage",
			serviceErr:  budgetErr,
			usage:       budgetUsage,
			wantState:   jobs.StateFailed,
			wantUsage:   &budgetUsage,
			wantErrCode: "output_budget_exhausted",
			wantErr:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := apimocks.NewMockThemeService(t)
			returned := testTheme()
			report := themegendomain.NewValidationReport(true, nil)
			if tt.serviceErr != nil {
				returned = themegendomain.Theme{}
				report = themegendomain.NewValidationReport(false, nil)
			}
			svc.EXPECT().Generate(mockAny(), mockAny(), mockAny()).
				Run(func(ctx context.Context, _ themegendomain.Brief, _ themegendomain.Edition) {
					jobs.ReportUsage(ctx, tt.usage)
				}).
				Return(returned, report, tt.serviceErr).
				Once()

			store := jobs.NewMemoryStore()
			h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil, api.WithJobStore(store))
			rec := httptest.NewRecorder()
			h.Generate(rec, themeAsyncRequest())
			require.Equal(t, http.StatusAccepted, rec.Code)

			var accepted struct {
				Data struct {
					JobID string `json:"jobId"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &accepted))
			job := themeWaitJob(t, store, accepted.Data.JobID, tt.wantState)
			require.Equal(t, tt.wantErr, false)

			if tt.wantErrCode != "" {
				require.NotNil(t, job.Error)
				assert.Equal(t, tt.wantErrCode, job.Error.Code)
				var details struct {
					Usage *jobs.TokenUsage `json:"usage"`
				}
				require.NoError(t, json.Unmarshal(job.Error.Details, &details))
				assert.Equal(t, tt.wantUsage, details.Usage)
				return
			}
			var result struct {
				Usage *jobs.TokenUsage `json:"usage"`
			}
			require.NoError(t, json.Unmarshal(job.Result, &result))
			assert.Equal(t, tt.wantUsage, result.Usage)
		})
	}
}
