package themegen_test

import (
	"context"
	"fmt"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type sequenceThemeValidator struct {
	reports []themegendomain.ValidationReport
	calls   int
}

func (s *sequenceThemeValidator) Validate(_ context.Context, _ themegendomain.Theme) themegendomain.ValidationReport {
	report := s.reports[len(s.reports)-1]
	if s.calls < len(s.reports) {
		report = s.reports[s.calls]
	}
	s.calls++
	return report
}

func TestServiceGenerateStages(t *testing.T) {
	invalid := themegendomain.NewFindingsReport([]themegendomain.Finding{
		themegendomain.NewFinding("css-braces", themegendomain.FindingSeverityError, "unbalanced braces"),
	})
	valid := themegendomain.NewValidationReport(true, nil)
	theme := themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
		"static/base.css": ":root{}",
	}, "")

	tests := []struct {
		name    string
		reports []themegendomain.ValidationReport
		want    []string
		wantErr bool
	}{
		{
			name:    "success - clean run",
			reports: []themegendomain.ValidationReport{valid},
			want:    []string{"drafting:0", "validating:0", "installing:0"},
		},
		{
			name:    "success - one repair",
			reports: []themegendomain.ValidationReport{invalid, valid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "installing:1"},
		},
		{
			name:    "error - still failing after two repairs",
			reports: []themegendomain.ValidationReport{invalid, invalid, invalid},
			want:    []string{"drafting:0", "validating:0", "repairing:1", "validating:1", "repairing:2", "validating:2"},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gen := stubGeneration{theme: theme}
			svc := themegendomain.NewService(gen, &sequenceThemeValidator{reports: tt.reports}, newStubStore(), nil, themegendomain.EditionBlog)
			var stages []string
			ctx := jobs.WithReporter(context.Background(), func(stage string, attempt int) {
				stages = append(stages, fmt.Sprintf("%s:%d", stage, attempt))
			})
			brief := themegendomain.NewBrief("A dark editorial theme", "dark", false)
			_, _, err := svc.Generate(ctx, brief, themegendomain.EditionBlog)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, stages)
		})
	}
}
