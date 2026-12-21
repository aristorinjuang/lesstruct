package themegen_test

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
	"github.com/aristorinjuang/lesstruct/modules/themegen"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubBudgetGeneration is a generation backend reporting a fixed budget.
type stubBudgetGeneration struct {
	theme  themegendomain.Theme
	budget time.Duration
}

func (g stubBudgetGeneration) GenerateTheme(context.Context, themegendomain.Brief, themegendomain.Edition, themegendomain.ThemeSources) (themegendomain.Theme, error) {
	return g.theme, nil
}

func (g stubBudgetGeneration) RepairTheme(context.Context, themegendomain.Brief, themegendomain.ThemeSources, themegendomain.Theme, []string) (themegendomain.Theme, error) {
	return g.theme, nil
}

func (g stubBudgetGeneration) ReviseTheme(context.Context, themegendomain.Brief, themegendomain.ThemeSources, themegendomain.Theme, []string) (themegendomain.Theme, error) {
	return g.theme, nil
}

func (g stubBudgetGeneration) GenerationBudget() time.Duration {
	return g.budget
}

// stubValidValidator accepts every theme so module wiring tests exercise
// the handler budget without the file-contract gate.
type stubValidValidator struct{}

func (stubValidValidator) Validate(context.Context, themegendomain.Theme) themegendomain.ValidationReport {
	return themegendomain.NewValidationReport(true, nil)
}

// stubReloader records Reload calls for module wiring tests.
type stubReloader struct {
	calls int
	err   error
}

func (s *stubReloader) Reload(context.Context) error {
	s.calls++
	return s.err
}

// stubSnapshotter renders a fixed document for module wiring tests.
type stubSnapshotter struct {
	doc string
	err error
}

func (s stubSnapshotter) SnapshotTheme(name string) (string, error) {
	if s.err != nil {
		return "", s.err
	}
	return s.doc, nil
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
			m := themegen.New(
				themegen.WithEdition(themegendomain.EditionBlog),
			)
			assert.Equal(t, "themegen", m.Name())
			assert.Equal(t, "0.1.0", m.Version())
			assert.Nil(t, m.Requires())
			assert.NotNil(t, m.Handler())
		})
	}
}

func TestModuleWithGenerateTimeout(t *testing.T) {
	theme := themegendomain.NewTheme(
		"midnight-serif",
		themegendomain.EditionBlog,
		map[string]string{"static/base.css": ":root{}"},
		"Dark.",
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
			gen := stubBudgetGeneration{theme: theme, budget: tt.serviceBudget}
			svc := themegendomain.NewService(gen, stubValidValidator{}, nil, nil, themegendomain.EditionBlog)
			store := jobs.NewMemoryStore()
			m := themegen.New(
				themegen.WithService(svc),
				themegen.WithJobStore(store),
				themegen.WithGenerateTimeout(tt.override),
			)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/themegen/generate",
				strings.NewReader(`{"description":"A dark editorial theme"}`))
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

func TestModuleWithPreviewKey(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - preview key option builds handler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := themegen.New(
				themegen.WithEdition(themegendomain.EditionBlog),
				themegen.WithPreviewKey([]byte("preview-test-key-32-bytes-long!!"), false),
			)
			assert.NotNil(t, m.Handler())
		})
	}
}
func TestModuleWithReloader(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - reloader option builds handler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := themegen.New(
				themegen.WithEdition(themegendomain.EditionBlog),
				themegen.WithReloader(&stubReloader{}),
			)
			assert.NotNil(t, m.Handler())
		})
	}
}

func TestModuleWithSnapshotRenderer(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "success - snapshot renderer option builds handler",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			m := themegen.New(
				themegen.WithEdition(themegendomain.EditionBlog),
				themegen.WithSnapshotRenderer(stubSnapshotter{doc: "<html></html>"}),
			)
			assert.NotNil(t, m.Handler())
		})
	}
}
