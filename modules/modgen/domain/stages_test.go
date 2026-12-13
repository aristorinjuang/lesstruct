package modgen_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sequenceValidator struct {
	reports []modgen.ValidationReport
	calls   int
}

func (s *sequenceValidator) Validate(_ context.Context, _ modgen.Project) modgen.ValidationReport {
	report := s.reports[len(s.reports)-1]
	if s.calls < len(s.reports) {
		report = s.reports[s.calls]
	}
	s.calls++
	return report
}

func TestServiceGenerateStages(t *testing.T) {
	invalid := modgen.NewFindingsReport([]modgen.Finding{
		modgen.NewFinding("module-go-parse", modgen.FindingSeverityError, "does not parse"),
	})
	valid := modgen.NewValidationReport(true, nil)

	tests := []struct {
		name    string
		reports []modgen.ValidationReport
		want    []string
		wantErr bool
	}{
		{
			name:    "success - clean run",
			reports: []modgen.ValidationReport{valid},
			want:    []string{"drafting:0", "validating:0", "installing:0"},
		},
		{
			name:    "success - one repair",
			reports: []modgen.ValidationReport{invalid, valid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "installing:1"},
		},
		{
			name:    "success - two repairs",
			reports: []modgen.ValidationReport{invalid, invalid, valid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "repairing:2", "validating:2", "installing:2"},
		},
		{
			name:    "error - still failing after two repairs",
			reports: []modgen.ValidationReport{invalid, invalid, invalid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "repairing:2", "validating:2"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &fakeGeneration{
				project:   validServiceProject(),
				repair:    validServiceProject(),
				repairSet: true,
			}
			svc := modgen.NewService(gen, &sequenceValidator{reports: tt.reports}, newFakeStore(), nil)
			var stages []string
			ctx := jobs.WithReporter(context.Background(), func(stage string, attempt int) {
				stages = append(stages, fmt.Sprintf("%s:%d", stage, attempt))
			})
			_, _, err := svc.Generate(ctx, modgen.NewBrief("A forum module", []string{"routes"}))
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, stages)
		})
	}
}
