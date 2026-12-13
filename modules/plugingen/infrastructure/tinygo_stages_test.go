package infrastructure_test

import (
	"context"
	"fmt"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestTinyGoBuilderBuildStages(t *testing.T) {
	tests := []struct {
		name    string
		want    []string
		wantErr bool
	}{
		{
			name: "success - compiling then installing",
			want: []string{"compiling:0", "installing:0"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			builder := infrastructure.NewTinyGoBuilder("tinygo", t.TempDir(), time.Minute, true, stubRun(hookWasm, nil, nil))
			var stages []string
			ctx := jobs.WithReporter(context.Background(), func(stage string, attempt int) {
				stages = append(stages, fmt.Sprintf("%s:%d", stage, attempt))
			})
			project := plugingendomain.NewProject(
				"my-plugin",
				"go",
				[]string{"before_save"},
				nil,
				map[string]string{"main.go": "package main\nfunc main() {}", "go.mod": "module example"},
				"",
			)
			_, err := builder.Build(ctx, project)
			if tt.wantErr {
				require.Error(t, err)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.want, stages)
		})
	}
}
