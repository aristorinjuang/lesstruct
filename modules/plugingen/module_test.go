package plugingen_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/plugingen"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubBudgetGeneration is a generation backend reporting a fixed budget.
type stubBudgetGeneration struct {
	project plugingendomain.Project
	budget  time.Duration
}

func (g stubBudgetGeneration) GenerateProject(context.Context, plugingendomain.Brief, plugingendomain.PluginSources) (plugingendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) RepairProject(context.Context, plugingendomain.Brief, plugingendomain.PluginSources, plugingendomain.Project, []string) (plugingendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) ReviseProject(context.Context, plugingendomain.Brief, plugingendomain.PluginSources, plugingendomain.Project, []string) (plugingendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) GenerationBudget() time.Duration {
	return g.budget
}

// stubValidValidator accepts every project so module wiring tests exercise
// the handler budget without the file-contract gate.
type stubValidValidator struct{}

func (stubValidValidator) Validate(context.Context, plugingendomain.Project) plugingendomain.ValidationReport {
	return plugingendomain.NewValidationReport(true, nil)
}

func TestModule(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - module metadata",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := plugingen.New()
			assert.Equal(t, "plugingen", m.Name())
			assert.Equal(t, "0.1.0", m.Version())
			assert.Nil(t, m.Requires())
			assert.NotNil(t, m.Handler())
		})
	}
}

func TestModuleWithGenerateTimeout(t *testing.T) {
	project := plugingendomain.NewProject(
		"my-plugin",
		"go",
		[]string{"before_save"},
		nil,
		map[string]string{"main.go": "package main\nfunc main() {}", "go.mod": "module x"},
		"R.",
	)

	tests := []struct {
		name          string
		serviceBudget time.Duration
		override      time.Duration
		wantBudget    int
		wantErr       bool
	}{
		{
			name:          "success - service budget applies without an override",
			serviceBudget: 123 * time.Second,
			override:      0,
			wantBudget:    123,
			wantErr:       false,
		},
		{
			name:          "success - the module override replaces the service budget",
			serviceBudget: 999 * time.Second,
			override:      77 * time.Second,
			wantBudget:    77,
			wantErr:       false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := stubBudgetGeneration{project: project, budget: tt.serviceBudget}
			svc := plugingendomain.NewService(gen, stubValidValidator{}, nil, nil)
			store := jobs.NewMemoryStore()
			m := plugingen.New(
				plugingen.WithService(svc),
				plugingen.WithJobStore(store),
				plugingen.WithGenerateTimeout(tt.override),
			)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/plugingen/generate",
				strings.NewReader(`{"description":"Uppercase titles","hooks":["before_save"]}`))
			req.Header.Set("Prefer", "respond-async")
			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "admin"})
			req = req.WithContext(ctx)
			rec := httptest.NewRecorder()
			m.Handler().Generate(rec, req)
			require.Equal(t, http.StatusAccepted, rec.Code)
			require.Equal(t, tt.wantErr, false)

			var accepted struct {
				Data struct {
					JobID string `json:"jobId"`
				} `json:"data"`
			}
			require.NoError(t, json.Unmarshal(rec.Body.Bytes(), &accepted))
			var done jobs.Job
			require.Eventually(t, func() bool {
				got, err := store.Get(context.Background(), accepted.Data.JobID)
				if err != nil {
					return false
				}
				done = got
				return got.State == jobs.StateSucceeded
			}, 5*time.Second, 5*time.Millisecond)
			assert.Equal(t, tt.wantBudget, done.BudgetSeconds)
		})
	}
}
