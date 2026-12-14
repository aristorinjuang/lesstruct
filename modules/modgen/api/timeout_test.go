package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/modgen/api"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// timeoutBudgetService wraps a fakeService and reports a generation budget,
// the way the domain Service delegates its backend's derived budget.
type timeoutBudgetService struct {
	*fakeService
	budget time.Duration
}

func (s *timeoutBudgetService) GenerationBudget() time.Duration {
	return s.budget
}

// blockingTimeoutService blocks until its context ends, then reports a
// generation timeout with the usage it recorded.
type blockingTimeoutService struct {
	*fakeService
	usage jobs.TokenUsage
}

func (s *blockingTimeoutService) Generate(ctx context.Context, _ modgendomain.Brief) (modgendomain.Project, modgendomain.ValidationReport, error) {
	jobs.ReportUsage(ctx, s.usage)
	<-ctx.Done()
	return modgendomain.Project{}, modgendomain.ValidationReport{}, fmt.Errorf("%w: %w", modgendomain.ErrGenerationTimeout, ctx.Err())
}

// reportedTimeoutService fails with a stale validation report alongside its
// error, the way a repair-round timeout surfaces from the domain service.
type reportedTimeoutService struct {
	*fakeService
	usage  jobs.TokenUsage
	report modgendomain.ValidationReport
	err    error
}

func (s *reportedTimeoutService) Generate(ctx context.Context, _ modgendomain.Brief) (modgendomain.Project, modgendomain.ValidationReport, error) {
	jobs.ReportUsage(ctx, s.usage)
	return modgendomain.Project{}, s.report, s.err
}

func TestModuleGenHandlerGenerationTimeout(t *testing.T) {
	timeoutUsage := jobs.TokenUsage{PromptTokens: 21, CompletionTokens: 1064, ReasoningTokens: 1033, TotalTokens: 1085}
	timeoutErr := fmt.Errorf("%w: model call timed out after 655s", modgendomain.ErrGenerationTimeout)

	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "async - job budget is the derived default without a service budget",
			run: func(t *testing.T) {
				svc := &fakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 13755, done.BudgetSeconds)
			},
		},
		{
			name: "async - job budget is the service-reported budget",
			run: func(t *testing.T) {
				svc := &timeoutBudgetService{fakeService: &fakeService{project: testModule()}, budget: 123 * time.Second}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 123, done.BudgetSeconds)
			},
		},
		{
			name: "async - the host override replaces the service budget",
			run: func(t *testing.T) {
				svc := &timeoutBudgetService{fakeService: &fakeService{project: testModule()}, budget: 999 * time.Second}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0,
					api.WithJobStore(store),
					api.WithGenerateTimeout(77*time.Second),
				)

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 77, done.BudgetSeconds)
			},
		},
		{
			name: "async - a timeout fails the job as generation_timeout with usage",
			run: func(t *testing.T) {
				svc := &fakeService{usage: timeoutUsage, err: timeoutErr}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				failed := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateFailed)
				require.NotNil(t, failed.Error)
				assert.Equal(t, http.StatusGatewayTimeout, failed.Error.Status)
				assert.Equal(t, "generation_timeout", failed.Error.Code)
				assert.Equal(t, "The model took too long", failed.Error.Message)
				var details struct {
					Usage *jobs.TokenUsage `json:"usage"`
				}
				require.NoError(t, json.Unmarshal(failed.Error.Details, &details))
				assert.Equal(t, &timeoutUsage, details.Usage)
			},
		},
		{
			name: "wait - a timeout answers 504 generation_timeout with usage in details",
			run: func(t *testing.T) {
				svc := &fakeService{usage: timeoutUsage, err: timeoutErr}
				h := api.NewModuleGenHandler(svc, nil, 0)

				payload, err := json.Marshal(map[string]any{"description": "A forum"})
				require.NoError(t, err)
				req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate", bytes.NewReader(payload)))
				rec := httptest.NewRecorder()
				h.Generate(rec, req)

				require.Equal(t, http.StatusGatewayTimeout, rec.Code)
				var env struct {
					Error *struct {
						Code    string `json:"code"`
						Message string `json:"message"`
						Details *struct {
							Usage *jobs.TokenUsage `json:"usage"`
						} `json:"details"`
					} `json:"error"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
				require.NotNil(t, env.Error)
				assert.Equal(t, "generation_timeout", env.Error.Code)
				assert.Equal(t, "The model took too long", env.Error.Message)
				require.NotNil(t, env.Error.Details)
				assert.Equal(t, &timeoutUsage, env.Error.Details.Usage)
			},
		},
		{
			name: "wait - the host override bounds the request",
			run: func(t *testing.T) {
				svc := &blockingTimeoutService{fakeService: &fakeService{}, usage: timeoutUsage}
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithGenerateTimeout(50*time.Millisecond))

				req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
					strings.NewReader(`{"description":"A forum"}`)))
				rec := httptest.NewRecorder()
				started := time.Now()
				h.Generate(rec, req)
				assert.Less(t, time.Since(started), 2*time.Second)
				require.Equal(t, http.StatusGatewayTimeout, rec.Code)
				assert.Contains(t, rec.Body.String(), "generation_timeout")
			},
		},
		{
			name: "async - a zero service budget falls back to the derived default",
			run: func(t *testing.T) {
				svc := &timeoutBudgetService{fakeService: &fakeService{project: testModule()}, budget: 0}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 13755, done.BudgetSeconds)
			},
		},
		{
			name: "async - a negative host override falls back to the service budget",
			run: func(t *testing.T) {
				svc := &timeoutBudgetService{fakeService: &fakeService{project: testModule()}, budget: 123 * time.Second}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0,
					api.WithJobStore(store),
					api.WithGenerateTimeout(-5*time.Second),
				)

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 123, done.BudgetSeconds)
			},
		},
		{
			name: "async - a sub-second host override ceils to one budget second",
			run: func(t *testing.T) {
				svc := &fakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0,
					api.WithJobStore(store),
					api.WithGenerateTimeout(500*time.Millisecond),
				)

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, 1, done.BudgetSeconds)
			},
		},
		{
			name: "wait - a repair timeout does not surface stale findings",
			run: func(t *testing.T) {
				report := modgendomain.NewFindingsReport([]modgendomain.Finding{
					modgendomain.NewFinding("module-go-parse", modgendomain.FindingSeverityError, "does not parse"),
				})
				svc := &reportedTimeoutService{fakeService: &fakeService{}, usage: timeoutUsage, report: report, err: timeoutErr}
				h := api.NewModuleGenHandler(svc, nil, 0)

				payload, err := json.Marshal(map[string]any{"description": "A forum"})
				require.NoError(t, err)
				req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate", bytes.NewReader(payload)))
				rec := httptest.NewRecorder()
				h.Generate(rec, req)

				require.Equal(t, http.StatusGatewayTimeout, rec.Code)
				var env struct {
					Error *struct {
						Code    string `json:"code"`
						Message string `json:"message"`
						Details *struct {
							Findings []struct {
								Rule     string `json:"rule"`
								Severity string `json:"severity"`
								Message  string `json:"message"`
							} `json:"findings"`
							Usage *jobs.TokenUsage `json:"usage"`
						} `json:"details"`
					} `json:"error"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
				require.NotNil(t, env.Error)
				assert.Equal(t, "generation_timeout", env.Error.Code)
				assert.Equal(t, "The model took too long", env.Error.Message)
				require.NotNil(t, env.Error.Details)
				assert.Empty(t, env.Error.Details.Findings)
				assert.Equal(t, &timeoutUsage, env.Error.Details.Usage)
			},
		},
		{
			name: "wait - a bare context deadline maps to generation_timeout",
			run: func(t *testing.T) {
				report := modgendomain.NewFindingsReport([]modgendomain.Finding{
					modgendomain.NewFinding("module-go-parse", modgendomain.FindingSeverityError, "does not parse"),
				})
				svc := &reportedTimeoutService{fakeService: &fakeService{}, usage: timeoutUsage, report: report, err: context.DeadlineExceeded}
				h := api.NewModuleGenHandler(svc, nil, 0)

				payload, err := json.Marshal(map[string]any{"description": "A forum"})
				require.NoError(t, err)
				req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate", bytes.NewReader(payload)))
				rec := httptest.NewRecorder()
				h.Generate(rec, req)

				require.Equal(t, http.StatusGatewayTimeout, rec.Code)
				var env struct {
					Error *struct {
						Code    string `json:"code"`
						Message string `json:"message"`
						Details *struct {
							Findings []struct {
								Rule     string `json:"rule"`
								Severity string `json:"severity"`
								Message  string `json:"message"`
							} `json:"findings"`
							Usage *jobs.TokenUsage `json:"usage"`
						} `json:"details"`
					} `json:"error"`
				}
				require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &env))
				require.NotNil(t, env.Error)
				assert.Equal(t, "generation_timeout", env.Error.Code)
				assert.Equal(t, "The model took too long", env.Error.Message)
				require.NotNil(t, env.Error.Details)
				assert.Empty(t, env.Error.Details.Findings)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
			require.Equal(t, tt.wantErr, false)
		})
	}
}
