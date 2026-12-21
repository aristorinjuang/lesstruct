package api_test

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/modgen/api"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// jobFakeService is a blocking ModuleService for the async job tests. Every
// job it starts must be released by the test before the test returns: the
// generation semaphore is package-level.
type jobFakeService struct {
	project modgendomain.Project
	report  modgendomain.ValidationReport
	err     error
	block   <-chan struct{}
	stage   string
	attempt int
	calls   atomic.Int32
}

func (f *jobFakeService) Generate(ctx context.Context, _ modgendomain.Brief) (modgendomain.Project, modgendomain.ValidationReport, error) {
	f.calls.Add(1)
	if f.stage != "" {
		jobs.Report(ctx, f.stage, f.attempt)
	}
	if f.block != nil {
		<-f.block
	}
	if f.err != nil {
		return modgendomain.Project{}, f.report, f.err
	}
	report := f.report
	if len(report.Findings) == 0 && !report.Valid {
		report = modgendomain.NewValidationReport(true, nil)
	}
	return f.project, report, nil
}

func (f *jobFakeService) Revise(_ context.Context, _ string, _ []string) (modgendomain.Project, modgendomain.ValidationReport, modgendomain.Revision, error) {
	if f.err != nil {
		return modgendomain.Project{}, f.report, modgendomain.Revision{}, f.err
	}
	return f.project, modgendomain.NewValidationReport(true, nil), modgendomain.NewRevision(2, f.project.RevisedAt, nil), nil
}

func (f *jobFakeService) Apply(context.Context, string, bool, bool) (modgendomain.Project, modgendomain.ApplyResult, error) {
	return f.project, modgendomain.ApplyResult{}, nil
}

func (f *jobFakeService) Unapply(context.Context, string, bool) (modgendomain.UnapplyResult, error) {
	return modgendomain.UnapplyResult{}, nil
}

func (f *jobFakeService) List(context.Context) ([]modgendomain.InstalledProject, error) {
	return []modgendomain.InstalledProject{}, nil
}

func (f *jobFakeService) Get(context.Context, string) (modgendomain.Project, error) {
	return f.project, nil
}

func (f *jobFakeService) Delete(context.Context, string) (bool, error) { return false, nil }

func (f *jobFakeService) Zip(context.Context, string) ([]byte, error) { return []byte("zip"), nil }

type jobEnvelope struct {
	Data struct {
		JobID string          `json:"jobId"`
		State string          `json:"state"`
		Job   json.RawMessage `json:"job"`
	} `json:"data"`
}

func asyncModuleRequest(description string) *http.Request {
	req := httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
		strings.NewReader(fmt.Sprintf(`{"description":%q,"surfaces":["routes"]}`, description)))
	req.Header.Set("Prefer", "respond-async")
	return withPrincipal(req)
}

func moduleStatus(t *testing.T, h *api.ModuleGenHandler, jobID string) (jobs.Job, string, int) {
	t.Helper()
	path := "/api/v1/modgen/generate/status"
	if jobID != "" {
		path += "/" + jobID
	}
	req := withPrincipal(httptest.NewRequest(http.MethodGet, path, nil))
	if jobID != "" {
		req = withChiParam(req, "jobId", jobID)
	}
	w := httptest.NewRecorder()
	h.GenerateStatus(w, req)
	if w.Code != http.StatusOK {
		return jobs.Job{}, "", w.Code
	}
	var env struct {
		Data struct {
			JobID string   `json:"jobId"`
			Job   jobs.Job `json:"job"`
		} `json:"data"`
	}
	require.NoError(t, json.Unmarshal(w.Body.Bytes(), &env))
	return env.Data.Job, env.Data.JobID, w.Code
}

func waitModuleJob(t *testing.T, store jobs.Store, id string, state jobs.State) jobs.Job {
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

// drainModuleJobs waits until every id reaches a terminal state, so a
// cleanup can release the package-level generation slots even when the
// test body failed before releasing them itself. It reports with Errorf
// rather than FailNow so it is safe to run from t.Cleanup.
func drainModuleJobs(t *testing.T, store jobs.Store, ids ...string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		done := true
		for _, id := range ids {
			if id == "" {
				continue
			}
			got, err := store.Get(context.Background(), id)
			if err != nil || (got.State != jobs.StateSucceeded && got.State != jobs.StateFailed) {
				done = false
				break
			}
		}
		if done {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("jobs %v did not finish within 5s", ids)
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
}

func TestModuleGenHandlerJobs(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "async success runs, reports stage, and matches the wait result",
			run: func(t *testing.T) {
				releaseCtx, release := context.WithCancel(context.Background())
				svc := &jobFakeService{
					project: testModule(),
					block:   releaseCtx.Done(),
					stage:   jobs.StageRepairing,
					attempt: 1,
				}
				store := jobs.NewMemoryStore()
				var jobID string
				t.Cleanup(func() {
					release()
					drainModuleJobs(t, store, jobID)
				})
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				jobID = accepted.Data.JobID
				require.Len(t, accepted.Data.JobID, 32)
				assert.Equal(t, "queued", accepted.Data.State)

				waitModuleJob(t, store, accepted.Data.JobID, jobs.StateRunning)
				var running jobs.Job
				require.Eventually(t, func() bool {
					got, err := store.Get(context.Background(), accepted.Data.JobID)
					if err == nil {
						running = got
					}
					return err == nil && got.Stage == jobs.StageRepairing && got.Attempt == 1
				}, 5*time.Second, 5*time.Millisecond)
				assert.Equal(t, jobs.StateRunning, running.State)

				release()
				done := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Contains(t, string(done.Result), `"name":"forum"`)

				// The wait path for the same service answers the same data.
				svc.block = nil
				waitW := httptest.NewRecorder()
				h.Generate(waitW, withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
					strings.NewReader(`{"description":"A forum","surfaces":["routes"]}`))))
				require.Equal(t, http.StatusOK, waitW.Code)
				var waitEnv struct {
					Data json.RawMessage `json:"data"`
				}
				require.NoError(t, json.Unmarshal(waitW.Body.Bytes(), &waitEnv))
				assert.Equal(t, string(waitEnv.Data), string(done.Result), "job result is byte-for-byte the wait answer")
			},
		},
		{
			name: "async failure carries the mapped error and findings",
			run: func(t *testing.T) {
				report := modgendomain.NewFindingsReport([]modgendomain.Finding{
					modgendomain.NewFinding("module-go-parse", modgendomain.FindingSeverityError, "module.go does not parse"),
				})
				svc := &jobFakeService{err: modgendomain.ErrGenerationFailed, report: report}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("Broken"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))

				failed := waitModuleJob(t, store, accepted.Data.JobID, jobs.StateFailed)
				require.NotNil(t, failed.Error)
				assert.Equal(t, http.StatusInternalServerError, failed.Error.Status)
				assert.Equal(t, "generation_failed", failed.Error.Code)
				assert.Contains(t, string(failed.Error.Details), "does not parse")

				viaStatus, _, code := moduleStatus(t, h, accepted.Data.JobID)
				assert.Equal(t, http.StatusOK, code)
				assert.Equal(t, jobs.StateFailed, viaStatus.State)
			},
		},
		{
			name: "bad brief is refused at once and creates no job",
			run: func(t *testing.T) {
				svc := &jobFakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				req := asyncModuleRequest("  ")
				w := httptest.NewRecorder()
				h.Generate(w, req)
				assert.Equal(t, http.StatusBadRequest, w.Code)
				assert.Contains(t, w.Body.String(), "invalid_brief")
				_, err := store.Latest(context.Background(), "module_generate")
				assert.ErrorIs(t, err, jobs.ErrNotFound)
			},
		},
		{
			name: "unknown job is 404 and latest returns the newest",
			run: func(t *testing.T) {
				svc := &jobFakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				_, _, code := moduleStatus(t, h, "deadbeefdeadbeefdeadbeefdeadbeef")
				assert.Equal(t, http.StatusNotFound, code)

				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)

				latest, latestID, code := moduleStatus(t, h, "")
				assert.Equal(t, http.StatusOK, code)
				assert.Equal(t, accepted.Data.JobID, latestID)
				assert.Equal(t, jobs.StateSucceeded, latest.State)
			},
		},
		{
			name: "queue full refuses the ninth waiting job",
			run: func(t *testing.T) {
				releaseCtx, release := context.WithCancel(context.Background())
				svc := &jobFakeService{project: testModule(), block: releaseCtx.Done()}
				store := jobs.NewMemoryStore()
				var ids []string
				t.Cleanup(func() {
					release()
					drainModuleJobs(t, store, ids...)
				})
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				enqueue := func() string {
					w := httptest.NewRecorder()
					h.Generate(w, asyncModuleRequest("A forum"))
					require.Equal(t, http.StatusAccepted, w.Code, "job %d accepted", len(ids)+1)
					var accepted jobEnvelope
					require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
					ids = append(ids, accepted.Data.JobID)
					return accepted.Data.JobID
				}
				// Fill both generation slots first and wait until the jobs
				// are running: a job counts as waiting until its goroutine
				// takes a slot, so the queue cap only bites once the
				// runners have actually started.
				first := enqueue()
				second := enqueue()
				waitModuleJob(t, store, first, jobs.StateRunning)
				waitModuleJob(t, store, second, jobs.StateRunning)
				for range 8 {
					enqueue()
				}
				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("one too many"))
				assert.Equal(t, http.StatusTooManyRequests, w.Code)
				assert.Contains(t, w.Body.String(), "generation_queue_full")

				release()
				for _, id := range ids {
					waitModuleJob(t, store, id, jobs.StateSucceeded)
				}
			},
		},
		{
			name: "cancelled request does not cancel the job",
			run: func(t *testing.T) {
				releaseCtx, release := context.WithCancel(context.Background())
				svc := &jobFakeService{project: testModule(), block: releaseCtx.Done()}
				store := jobs.NewMemoryStore()
				var jobID string
				t.Cleanup(func() {
					release()
					drainModuleJobs(t, store, jobID)
				})
				h := api.NewModuleGenHandler(svc, nil, 0, api.WithJobStore(store))

				ctx, cancel := context.WithCancel(context.Background())
				req := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
					strings.NewReader(`{"description":"A forum","surfaces":["routes"]}`)).WithContext(ctx))
				req.Header.Set("Prefer", "respond-async")
				w := httptest.NewRecorder()
				h.Generate(w, req)
				require.Equal(t, http.StatusAccepted, w.Code)
				var accepted jobEnvelope
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				jobID = accepted.Data.JobID
				cancel()
				release()
				waitModuleJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
			},
		},
		{
			name: "observer is called exactly once per job",
			run: func(t *testing.T) {
				svc := &jobFakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				var calls atomic.Int32
				observed := make(chan jobs.Job, 1)
				h := api.NewModuleGenHandler(svc, nil, 0,
					api.WithJobStore(store),
					api.WithJobObserver(func(job jobs.Job) {
						calls.Add(1)
						observed <- job
					}),
				)
				w := httptest.NewRecorder()
				h.Generate(w, asyncModuleRequest("A forum"))
				require.Equal(t, http.StatusAccepted, w.Code)
				select {
				case job := <-observed:
					assert.Equal(t, jobs.StateSucceeded, job.State)
				case <-time.After(5 * time.Second):
					t.Fatal("observer was not called")
				}
				assert.Equal(t, int32(1), calls.Load())
			},
		},
		{
			name: "status requires publish and a service",
			run: func(t *testing.T) {
				svc := &jobFakeService{project: testModule()}
				store := jobs.NewMemoryStore()
				roles := stubModGenRoles{publish: map[string]bool{"Contributor": true}}
				h := api.NewModuleGenHandler(svc, nil, 0,
					api.WithJobStore(store),
					api.WithRoleService(roles),
				)

				anon := httptest.NewRequest(http.MethodGet, "/api/v1/modgen/generate/status", nil)
				w := httptest.NewRecorder()
				h.GenerateStatus(w, anon)
				assert.Equal(t, http.StatusUnauthorized, w.Code)

				member := withRolesPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/modgen/generate/status", nil), "Commentator")
				w = httptest.NewRecorder()
				h.GenerateStatus(w, member)
				assert.Equal(t, http.StatusForbidden, w.Code)

				nilHandler := api.NewModuleGenHandler(nil, nil, 0)
				w = httptest.NewRecorder()
				nilHandler.GenerateStatus(w, withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/modgen/generate/status", nil)))
				assert.Equal(t, http.StatusServiceUnavailable, w.Code)
			},
		},
		{
			name: "Prefer wait keeps the busy refusal",
			run: func(t *testing.T) {
				releaseCtx, release := context.WithCancel(context.Background())
				svc := &jobFakeService{project: testModule(), block: releaseCtx.Done()}
				h := api.NewModuleGenHandler(svc, nil, 0)

				var wg sync.WaitGroup
				t.Cleanup(func() {
					release()
					wg.Wait()
				})
				for range 2 {
					wg.Go(func() {
						w := httptest.NewRecorder()
						h.Generate(w, withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
							strings.NewReader(`{"description":"A forum"}`))))
					})
				}
				require.Eventually(t, func() bool { return svc.calls.Load() == 2 }, 5*time.Second, 5*time.Millisecond)

				waitReq := withPrincipal(httptest.NewRequest(http.MethodPost, "/api/v1/modgen/generate",
					strings.NewReader(`{"description":"third"}`)))
				waitReq.Header.Set("Prefer", "wait")
				w := httptest.NewRecorder()
				h.Generate(w, waitReq)
				assert.Equal(t, http.StatusTooManyRequests, w.Code)
				assert.Contains(t, w.Body.String(), "generation_busy")

				release()
				wg.Wait()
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
