package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/api"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestPluginGenHandlerRevise(t *testing.T) {
	tests := []struct {
		name     string
		body     string
		err      error
		wantCode int
		wantBody string
		wantErr  bool
	}{
		{
			name:     "success - wait returns revision",
			body:     `{"feedback":["shorter log"]}`,
			wantCode: http.StatusOK,
			wantBody: `"revision":2`,
		},
		{
			name:     "error - unknown project answers 404",
			body:     `{"feedback":["x"]}`,
			err:      plugingendomain.ErrProjectNotFound,
			wantCode: http.StatusNotFound,
		},
		{
			name:     "error - no model answers 503",
			body:     `{"feedback":["x"]}`,
			err:      plugingendomain.ErrGenerationUnavailable,
			wantCode: http.StatusServiceUnavailable,
			wantBody: "generation_unavailable",
		},
		{
			name:     "error - oversized previous file answers 422",
			body:     `{"feedback":["x"]}`,
			err:      plugingendomain.ErrReviseTooLarge,
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "revise_too_large",
		},
		{
			name:     "error - revision changing grants answers 422",
			body:     `{"feedback":["x"]}`,
			err:      plugingendomain.ErrReviseGrantsChanged,
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "revise_grants_changed",
		},
		{
			name:     "error - manifest-less project answers 422",
			body:     `{"feedback":["x"]}`,
			err:      plugingendomain.ErrProjectNotGenerated,
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "project_not_generated",
		},
		{
			name:     "error - empty feedback answers 422",
			body:     `{"feedback":[]}`,
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "invalid_feedback",
		},
		{
			name:     "error - unknown field answers 400",
			body:     `{"feedback":["x"],"bogus":true}`,
			wantCode: http.StatusBadRequest,
			wantErr:  true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := &fakeService{project: testProject(), err: tt.err}
			h := api.NewPluginGenHandler(svc, nil, nil, 0)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/plugingen/projects/my-plugin/revise", strings.NewReader(tt.body))
			req = withChiParam(withPrincipal(req), "name", "my-plugin")
			w := httptest.NewRecorder()
			h.Revise(w, req)
			assert.Equal(t, tt.wantCode, w.Code)
			if tt.wantBody != "" {
				assert.Contains(t, w.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestPluginGenHandlerReviseAsync(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "success - async 202 and status answers for revise job",
			run: func(t *testing.T) {
				svc := &fakeService{project: testProject()}
				store := jobs.NewMemoryStore()
				h := api.NewPluginGenHandler(svc, nil, nil, 0, api.WithJobStore(store))

				req := httptest.NewRequest(http.MethodPost, "/api/v1/plugingen/projects/my-plugin/revise", strings.NewReader(`{"feedback":["shorter"]}`))
				req.Header.Set("Prefer", "respond-async")
				req = withChiParam(withPrincipal(req), "name", "my-plugin")
				w := httptest.NewRecorder()
				h.Revise(w, req)
				require.Equal(t, http.StatusAccepted, w.Code)

				var accepted struct {
					Data struct {
						JobID string `json:"jobId"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))

				var done jobs.Job
				require.Eventually(t, func() bool {
					got, err := store.Get(context.Background(), accepted.Data.JobID)
					if err != nil {
						return false
					}
					done = got
					return got.State == jobs.StateSucceeded
				}, 5*time.Second, 5*time.Millisecond)
				assert.Equal(t, "plugin_revise", done.Kind)
				assert.Equal(t, 9825, done.BudgetSeconds)
				assert.Contains(t, string(done.Result), `"revision":2`)

				statusReq := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/plugingen/generate/status/"+accepted.Data.JobID, nil))
				sw := httptest.NewRecorder()
				h.GenerateStatus(sw, statusReq)
				assert.Equal(t, http.StatusOK, sw.Code)
				assert.Contains(t, sw.Body.String(), accepted.Data.JobID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}
