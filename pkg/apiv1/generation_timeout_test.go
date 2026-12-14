package client_test

import (
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// TestGenerationTimeoutsCoverServerBudgets pins the client defaults to one
// full first attempt plus its doubled-budget retry at the servers' slowest
// sizing (655s + 1310s = 1965s at the default 100 tokens/second windows),
// so the attempt-plus-retry run the per-call windows exist for can finish
// end to end through this client.
func TestGenerationTimeoutsCoverServerBudgets(t *testing.T) {
	tests := []struct {
		name    string
		timeout time.Duration
		minimum time.Duration
		wantErr bool
	}{
		{
			name:    "success - module timeout covers one full attempt plus retry",
			timeout: client.ModuleGenerateTimeout,
			minimum: 1965 * time.Second,
			wantErr: false,
		},
		{
			name:    "success - plugin timeout covers one full attempt plus retry",
			timeout: client.PluginGenerateTimeout,
			minimum: 1965 * time.Second,
			wantErr: false,
		},
		{
			name:    "success - theme timeout covers one full attempt plus retry",
			timeout: client.ThemeGenerateTimeout,
			minimum: 1965 * time.Second,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			require.Equal(t, tt.wantErr, false)
			assert.GreaterOrEqual(t, tt.timeout, tt.minimum)
		})
	}
}
