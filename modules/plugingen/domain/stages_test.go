package plugingen_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	plugingen "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sequenceValidator struct {
	reports []plugingen.ValidationReport
	calls   int
}

func (s *sequenceValidator) Validate(_ context.Context, _ plugingen.Project) plugingen.ValidationReport {
	report := s.reports[len(s.reports)-1]
	if s.calls < len(s.reports) {
		report = s.reports[s.calls]
	}
	s.calls++
	return report
}

func TestServiceGenerateStages(t *testing.T) {
	invalid := plugingen.NewFindingsReport([]plugingen.Finding{
		plugingen.NewFinding("project-go-parse", plugingen.FindingSeverityError, "does not parse"),
	})
	valid := plugingen.NewValidationReport(true, nil)

	tests := []struct {
		name    string
		reports []plugingen.ValidationReport
		want    []string
		wantErr bool
	}{
		{
			name:    "success - clean run",
			reports: []plugingen.ValidationReport{valid},
			want:    []string{"drafting:0", "validating:0", "installing:0"},
		},
		{
			name:    "success - two repairs",
			reports: []plugingen.ValidationReport{invalid, invalid, valid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "repairing:2", "validating:2", "installing:2"},
		},
		{
			name:    "error - still failing after two repairs",
			reports: []plugingen.ValidationReport{invalid, invalid, invalid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "repairing:2", "validating:2"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := &fakeGeneration{project: validProject(), repair: validProject()}
			svc := plugingen.NewService(&genAdapter{inner: gen}, &sequenceValidator{reports: tt.reports}, newFakeStore(), nil)
			var stages []string
			ctx := jobs.WithReporter(context.Background(), func(stage string, attempt int) {
				stages = append(stages, fmt.Sprintf("%s:%d", stage, attempt))
			})
			brief := plugingen.NewBrief("Uppercase titles", "go", []string{"before_save"}, []string{"log_info"})
			_, _, err := svc.Generate(ctx, brief)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, stages)
		})
	}
}
