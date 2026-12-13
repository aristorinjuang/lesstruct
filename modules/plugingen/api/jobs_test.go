package api_test

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/api"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func pluginAsyncGenerateRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/plugingen/generate",
		strings.NewReader(`{"description":"Uppercase titles","hooks":["before_save"]}`))
	req.Header.Set("Prefer", "respond-async")
	return withPrincipal(req)
}

func pluginAsyncBuildRequest() *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/plugingen/projects/my-plugin/build", nil)
	req.Header.Set("Prefer", "respond-async")
	req = withPrincipal(req)
	return withChiParam(req, "name", "my-plugin")
}

func pluginAcceptedID(t *testing.T, body []byte) string {
	t.Helper()
	var env struct {
		Data struct {
			JobID string `json:"jobId"`
			State string `json:"state"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(body, &env))
	require.Len(t, env.Data.JobID, 32)
	assert.Equal(t, "queued", env.Data.State)
	return env.Data.JobID
}

func pluginWaitJob(t *testing.T, store jobs.Store, id string, state jobs.State) jobs.Job {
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

func TestPluginGenHandlerJobs(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "async generate succeeds and build status ignores the name",
			run: func(t *testing.T) {
				releaseGen := make(chan struct{})
				releaseBuild := make(chan struct{})
				svc := &fakeService{
					project:       testProject(),
					buildResult:   plugingendomain.NewBuildResult(true, false),
					blockGenerate: releaseGen,
					blockBuild:    releaseBuild,
				}
				store := jobs.NewMemoryStore()
				var observed atomic.Int32
				h := api.NewPluginGenHandler(svc, nil, nil, 0,
					api.WithJobStore(store),
					api.WithJobObserver(func(jobs.Job) { observed.Add(1) }),
				)

				w := httptest.NewRecorder()
				h.Generate(w, pluginAsyncGenerateRequest())
				require.Equal(t, http.StatusAccepted, w.Code)
				genID := pluginAcceptedID(t, w.Body.Bytes())
				pluginWaitJob(t, store, genID, jobs.StateRunning)
				close(releaseGen)
				gen := pluginWaitJob(t, store, genID, jobs.StateSucceeded)
				assert.Contains(t, string(gen.Result), `"name":"my-plugin"`)

				bw := httptest.NewRecorder()
				h.Build(bw, pluginAsyncBuildRequest())
				require.Equal(t, http.StatusAccepted, bw.Code)
				buildID := pluginAcceptedID(t, bw.Body.Bytes())
				close(releaseBuild)
				build := pluginWaitJob(t, store, buildID, jobs.StateSucceeded)
				assert.Contains(t, string(build.Result), `"installed":true`)

				// BuildStatus answers by id even under another project name.
				statusReq := withPrincipal(httptest.NewRequest(http.MethodGet,
					"/api/v1/plugingen/projects/anything/build/status/"+buildID, nil))
				statusReq = withChiParam(withChiParam(statusReq, "name", "anything"), "jobId", buildID)
				sw := httptest.NewRecorder()
				h.BuildStatus(sw, statusReq)
				assert.Equal(t, http.StatusOK, sw.Code)
				assert.Equal(t, "no-store", sw.Header().Get("Cache-Control"))
				require.Eventually(t, func() bool { return observed.Load() == 2 }, 5*time.Second, 5*time.Millisecond)
			},
		},
		{
			name: "async failure carries the mapped error",
			run: func(t *testing.T) {
				svc := &fakeService{project: testProject(), err: plugingendomain.ErrGenerationFailed}
				store := jobs.NewMemoryStore()
				h := api.NewPluginGenHandler(svc, nil, nil, 0, api.WithJobStore(store))
				w := httptest.NewRecorder()
				h.Generate(w, pluginAsyncGenerateRequest())
				require.Equal(t, http.StatusAccepted, w.Code)
				failed := pluginWaitJob(t, store, pluginAcceptedID(t, w.Body.Bytes()), jobs.StateFailed)
				require.NotNil(t, failed.Error)
				assert.Equal(t, "generation_failed", failed.Error.Code)
				assert.Equal(t, http.StatusInternalServerError, failed.Error.Status)
			},
		},
		{
			name: "build queue full refuses beyond four waiting",
			run: func(t *testing.T) {
				release := make(chan struct{})
				svc := &fakeService{
					project:     testProject(),
					buildResult: plugingendomain.NewBuildResult(true, true),
					blockBuild:  release,
				}
				store := jobs.NewMemoryStore()
				h := api.NewPluginGenHandler(svc, nil, nil, 0, api.WithJobStore(store))
				var ids []string
				for range 5 {
					w := httptest.NewRecorder()
					h.Build(w, pluginAsyncBuildRequest())
					require.Equal(t, http.StatusAccepted, w.Code)
					ids = append(ids, pluginAcceptedID(t, w.Body.Bytes()))
				}
				w := httptest.NewRecorder()
				h.Build(w, pluginAsyncBuildRequest())
				assert.Equal(t, http.StatusTooManyRequests, w.Code)
				assert.Contains(t, w.Body.String(), "build_queue_full")
				close(release)
				for _, id := range ids {
					pluginWaitJob(t, store, id, jobs.StateSucceeded)
				}
			},
		},
		{
			name: "unknown job is 404 and bad brief creates no job",
			run: func(t *testing.T) {
				svc := &fakeService{project: testProject()}
				store := jobs.NewMemoryStore()
				h := api.NewPluginGenHandler(svc, nil, nil, 0, api.WithJobStore(store))

				req := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/plugingen/generate/status/nope", nil))
				req = withChiParam(req, "jobId", "nope")
				w := httptest.NewRecorder()
				h.GenerateStatus(w, req)
				assert.Equal(t, http.StatusNotFound, w.Code)
				assert.Contains(t, w.Body.String(), "not_found")

				bad := pluginAsyncGenerateRequest()
				bad.Body = http.NoBody
				bw := httptest.NewRecorder()
				// empty body decodes to an invalid request, still no job
				h.Generate(bw, bad)
				assert.Equal(t, http.StatusBadRequest, bw.Code)
				_, err := store.Latest(context.Background(), "plugin_generate")
				assert.ErrorIs(t, err, jobs.ErrNotFound)
			},
		},
		{
			name: "status endpoints require publish",
			run: func(t *testing.T) {
				svc := &fakeService{project: testProject()}
				roles := stubPluginGenRoles{publish: map[string]bool{"Contributor": true}}
				h := api.NewPluginGenHandler(svc, nil, nil, 0, api.WithRoleService(roles))

				req := withRolesMember(httptest.NewRequest(http.MethodGet, "/api/v1/plugingen/generate/status", nil), "Commentator")
				w := httptest.NewRecorder()
				h.GenerateStatus(w, req)
				assert.Equal(t, http.StatusForbidden, w.Code)

				anon := httptest.NewRequest(http.MethodGet, "/api/v1/plugingen/projects/x/build/status/y", nil)
				anon = withChiParam(anon, "jobId", "y")
				bw := httptest.NewRecorder()
				h.BuildStatus(bw, anon)
				assert.Equal(t, http.StatusUnauthorized, bw.Code)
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
