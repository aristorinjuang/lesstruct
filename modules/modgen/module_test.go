package modgen_test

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
	"github.com/aristorinjuang/lesstruct/modules/modgen"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestModule(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - module metadata",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := modgen.New()
			assert.Equal(t, "modgen", m.Name())
			assert.Equal(t, "0.1.0", m.Version())
			assert.Nil(t, m.Requires())
			assert.Nil(t, m.Optional())
			assert.NotNil(t, m.Handler())
			assert.Nil(t, m.Service())
			require.NoError(t, m.Init(kernel.NewHost(nil)))
			require.NoError(t, m.Shutdown())
			require.Equal(t, tt.wantErr, false)
			require.NoError(t, m.AdminManifest().Validate())
		})
	}
}

// stubBudgetGeneration is a generation backend reporting a fixed budget.
type stubBudgetGeneration struct {
	project modgendomain.Project
	budget  time.Duration
}

func (g stubBudgetGeneration) GenerateProject(context.Context, modgendomain.Brief, modgendomain.ModuleSources) (modgendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) RepairProject(context.Context, modgendomain.Brief, modgendomain.ModuleSources, modgendomain.Project, []string) (modgendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) ReviseProject(context.Context, modgendomain.Brief, modgendomain.ModuleSources, modgendomain.Project, []string) (modgendomain.Project, error) {
	return g.project, nil
}

func (g stubBudgetGeneration) GenerationBudget() time.Duration {
	return g.budget
}

// stubValidValidator accepts every project so module wiring tests exercise
// the handler budget without the file-contract gate.
type stubValidValidator struct{}

func (stubValidValidator) Validate(context.Context, modgendomain.Project) modgendomain.ValidationReport {
	return modgendomain.NewValidationReport(true, nil)
}

func TestModuleWithService(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - service adopted",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := modgendomain.NewService(nil, modgendomain.NewValidator(), nil, nil)
			m := modgen.New(
				modgen.WithService(svc),
				modgen.WithLogger(nil),
				modgen.WithApplyTimeout(0),
			)
			require.Equal(t, tt.wantErr, false)
			assert.NotNil(t, m.Service())
			assert.NotNil(t, m.Handler())
		})
	}
}

func TestModuleWithGenerateTimeout(t *testing.T) {
	project := modgendomain.NewProject(
		"forum",
		[]string{"routes"},
		map[string]string{"module.go": "package forum"},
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
			svc := modgendomain.NewService(gen, stubValidValidator{}, nil, nil)
			store := jobs.NewMemoryStore()
			m := modgen.New(
				modgen.WithService(svc),
				modgen.WithJobStore(store),
				modgen.WithGenerateTimeout(tt.override),
			)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
				strings.NewReader(`{"description":"A forum","surfaces":["routes"]}`))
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
