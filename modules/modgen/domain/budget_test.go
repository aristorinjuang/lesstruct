package modgen_test

import (
	"context"
	"testing"
	"time"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type plainGeneration struct{}

func (plainGeneration) GenerateProject(context.Context, modgen.Brief, modgen.ModuleSources) (modgen.Project, error) {
	return modgen.Project{}, nil
}

func (plainGeneration) RepairProject(context.Context, modgen.Brief, modgen.ModuleSources, modgen.Project, []string) (modgen.Project, error) {
	return modgen.Project{}, nil
}

func (plainGeneration) ReviseProject(context.Context, modgen.Brief, modgen.ModuleSources, modgen.Project, []string) (modgen.Project, error) {
	return modgen.Project{}, nil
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
		generation modgen.ModuleGenerationService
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
			svc := modgen.NewService(tt.generation, nil, nil, nil)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.GenerationBudget())
		})
	}
}

func TestServiceReviseBudget(t *testing.T) {
	tests := []struct {
		name       string
		generation modgen.ModuleGenerationService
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
			svc := modgen.NewService(tt.generation, nil, nil, nil)
			require.Equal(t, tt.wantErr, false)
			assert.Equal(t, tt.expected, svc.ReviseBudget())
		})
	}
}
