package themegen_test

import (
	"context"
	"testing"
	"time"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type plainGeneration struct{}

func (plainGeneration) GenerateTheme(context.Context, themegendomain.Brief, themegendomain.Edition, themegendomain.ThemeSources) (themegendomain.Theme, error) {
	return themegendomain.Theme{}, nil
}

func (plainGeneration) RepairTheme(context.Context, themegendomain.Brief, themegendomain.ThemeSources, themegendomain.Theme, []string) (themegendomain.Theme, error) {
	return themegendomain.Theme{}, nil
}

func (plainGeneration) ReviseTheme(context.Context, themegendomain.Brief, themegendomain.ThemeSources, themegendomain.Theme, []string) (themegendomain.Theme, error) {
	return themegendomain.Theme{}, nil
}

type budgetedGeneration struct {
	plainGeneration
	budget       time.Duration
	reviseBudget time.Duration
}

func (g budgetedGeneration) GenerationBudget() time.Duration {
	return g.budget
}

func (g budgetedGeneration) ReviseBudget() time.Duration {
	return g.reviseBudget
}

func TestServiceGenerationBudget(t *testing.T) {
	tests := []struct {
		name       string
		generation themegendomain.ThemeGenerationService
		expected   time.Duration
		wantErr    bool
	}{
		{
			name:       "success - reports the backend budget",
			generation: budgetedGeneration{budget: 42 * time.Second},
			expected:   42 * time.Second,
			wantErr:    false,
		},
		{
			name:       "success - a backend without a budget reports zero",
			generation: plainGeneration{},
			expected:   0,
			wantErr:    false,
		},
		{
			name:       "success - no backend reports zero",
			generation: nil,
			expected:   0,
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := themegendomain.NewService(tt.generation, nil, nil, nil, themegendomain.EditionBlog)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.GenerationBudget())
		})
	}
}

func TestServiceReviseBudget(t *testing.T) {
	tests := []struct {
		name       string
		generation themegendomain.ThemeGenerationService
		expected   time.Duration
		wantErr    bool
	}{
		{
			name:       "success - reports the backend revise budget",
			generation: budgetedGeneration{reviseBudget: 84 * time.Second},
			expected:   84 * time.Second,
			wantErr:    false,
		},
		{
			name:       "success - a backend without a budget reports zero",
			generation: plainGeneration{},
			expected:   0,
			wantErr:    false,
		},
		{
			name:       "success - no backend reports zero",
			generation: nil,
			expected:   0,
			wantErr:    false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := themegendomain.NewService(tt.generation, nil, nil, nil, themegendomain.EditionBlog)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.ReviseBudget())
		})
	}
}
