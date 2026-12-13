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
	"github.com/aristorinjuang/lesstruct/modules/themegen/api"
	apimocks "github.com/aristorinjuang/lesstruct/modules/themegen/api/mocks"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func themeAsyncRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/themegen/generate",
		strings.NewReader(`{"description":"A dark editorial theme"}`))
	req.Header.Set("Prefer", "respond-async")
	return withPrincipal(req)
}

func themeWaitJob(t *testing.T, store jobs.Store, id string, state jobs.State) jobs.Job {
	t.Helper()
	var job jobs.Job
	require.Eventually(t, func() bool {
		got, err := store.Get(context.Background(), id)
		if err != nil {
			return false
		}
		job = got
		return got.State == state
	}, 5*time.Second, 5*time.Millisecond)
	return job
}

func TestThemGenHandlerJobs(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "async success reports stage and matches the wait result",
			run: func(t *testing.T) {
				release := make(chan struct{})
				svc := apimocks.NewMockThemeService(t)
				svc.EXPECT().Generate(mockAny(), mockAny(), mockAny()).
					Run(func(ctx context.Context, _ themegendomain.Brief, _ themegendomain.Edition) {
						jobs.Report(ctx, jobs.StageValidating, 0)
						<-release
					}).
					Return(testTheme(), themegendomain.NewValidationReport(true, nil), nil).
					Once()
				store := jobs.NewMemoryStore()
				h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, themeAsyncRequest())
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted struct {
					Data struct {
						JobID string `json:"jobId"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				require.Len(t, accepted.Data.JobID, 32)

				themeWaitJob(t, store, accepted.Data.JobID, jobs.StateRunning)
				var running jobs.Job
				require.Eventually(t, func() bool {
					got, err := store.Get(context.Background(), accepted.Data.JobID)
					if err == nil {
						running = got
					}
					return err == nil && got.Stage == jobs.StageValidating
				}, 5*time.Second, 5*time.Millisecond)
				assert.Equal(t, jobs.StateRunning, running.State)
				close(release)
				done := themeWaitJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Contains(t, string(done.Result), `"name":"midnight-serif"`)

				statusReq := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/themegen/generate/status", nil))
				sw := httptest.NewRecorder()
				h.GenerateStatus(sw, statusReq)
				assert.Equal(t, http.StatusOK, sw.Code)
				assert.Contains(t, sw.Body.String(), accepted.Data.JobID)
				assert.Equal(t, "no-store", sw.Header().Get("Cache-Control"))
			},
		},
		{
			name: "async failure carries findings in details",
			run: func(t *testing.T) {
				report := themegendomain.NewFindingsReport([]themegendomain.Finding{
					themegendomain.NewFinding("css-braces", themegendomain.FindingSeverityError, "unbalanced braces"),
				})
				svc := apimocks.NewMockThemeService(t)
				svc.EXPECT().Generate(mockAny(), mockAny(), mockAny()).
					Return(themegendomain.Theme{}, report, themegendomain.ErrGenerationFailed).
					Once()
				store := jobs.NewMemoryStore()
				h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, themeAsyncRequest())
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted struct {
					Data struct {
						JobID string `json:"jobId"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				failed := themeWaitJob(t, store, accepted.Data.JobID, jobs.StateFailed)
				require.NotNil(t, failed.Error)
				assert.Equal(t, "generation_failed", failed.Error.Code)
				assert.Contains(t, string(failed.Error.Details), "unbalanced braces")
			},
		},
		{
			name: "unknown job is 404 and status requires publish",
			run: func(t *testing.T) {
				svc := apimocks.NewMockThemeService(t)
				roles := stubThemeGenRoles{publish: map[string]bool{"Contributor": true}}
				h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil, api.WithRoleService(roles))

				member := withRolesPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/themegen/generate/status/nope", nil), "Commentator")
				member = withChiParam(member, "jobId", "nope")
				w := httptest.NewRecorder()
				h.GenerateStatus(w, member)
				assert.Equal(t, http.StatusForbidden, w.Code)

				// Without a role service every authenticated user may poll.
				svc2 := apimocks.NewMockThemeService(t)
				open := api.NewThemGenHandler(svc2, nil, nil, themegendomain.EditionBlog, nil)
				req := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/themegen/generate/status/nope", nil))
				req = withChiParam(req, "jobId", "nope")
				w = httptest.NewRecorder()
				open.GenerateStatus(w, req)
				assert.Equal(t, http.StatusNotFound, w.Code)
				assert.Contains(t, w.Body.String(), "not_found")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t)
			require.Equal(t, false, tt.wantErr)
		})
	}
}
