package jobs_test

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func testJob(id, kind string, created time.Time) jobs.Job {
	return jobs.Job{
		ID:            id,
		Kind:          kind,
		State:         jobs.StateQueued,
		CreatedAt:     created,
		BudgetSeconds: 30,
	}
}

// waitFor polls until the job reaches state or the deadline passes.
func waitFor(t *testing.T, store jobs.Store, id string, state jobs.State) jobs.Job {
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

func TestMemoryStore(t *testing.T) {
	base := time.Date(2026, 12, 13, 10, 0, 0, 0, time.UTC)
	tests := []struct {
		name    string
		run     func(t *testing.T, store *jobs.MemoryStore)
		wantErr bool
	}{
		{
			name: "create and get round-trips",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				job := testJob("aaa", "module_generate", base)
				require.NoError(t, store.Create(context.Background(), job))
				got, err := store.Get(context.Background(), "aaa")
				require.NoError(t, err)
				assert.Equal(t, "module_generate", got.Kind)
				assert.Equal(t, jobs.StateQueued, got.State)
				assert.Equal(t, base, got.CreatedAt)
			},
		},
		{
			name:    "unknown id is not found",
			wantErr: true,
			run: func(t *testing.T, store *jobs.MemoryStore) {
				_, err := store.Get(context.Background(), "missing")
				require.ErrorIs(t, err, jobs.ErrNotFound)
			},
		},
		{
			name: "latest ignores other kinds",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				require.NoError(t, store.Create(context.Background(), testJob("a1", "kind_a", base)))
				require.NoError(t, store.Create(context.Background(), testJob("b1", "kind_b", base.Add(time.Hour))))
				require.NoError(t, store.Create(context.Background(), testJob("a2", "kind_a", base.Add(30*time.Minute))))
				got, err := store.Latest(context.Background(), "kind_a")
				require.NoError(t, err)
				assert.Equal(t, "a2", got.ID)
			},
		},
		{
			name:    "latest with none is not found",
			wantErr: true,
			run: func(t *testing.T, store *jobs.MemoryStore) {
				_, err := store.Latest(context.Background(), "kind_a")
				require.ErrorIs(t, err, jobs.ErrNotFound)
			},
		},
		{
			name: "update replaces and unknown update fails",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				require.NoError(t, store.Create(context.Background(), testJob("u1", "k", base)))
				job := testJob("u1", "k", base)
				job.State = jobs.StateRunning
				job.Stage = jobs.StageDrafting
				require.NoError(t, store.Update(context.Background(), job))
				got, err := store.Get(context.Background(), "u1")
				require.NoError(t, err)
				assert.Equal(t, jobs.StateRunning, got.State)
				assert.Equal(t, jobs.StageDrafting, got.Stage)

				ghost := testJob("ghost", "k", base)
				assert.ErrorIs(t, store.Update(context.Background(), ghost), jobs.ErrNotFound)
			},
		},
		{
			name: "cap evicts oldest finished, never queued",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				capped := jobs.NewMemoryStore(
					jobs.WithMaxFinished(2),
					jobs.WithMemoryClock(func() time.Time { return base }),
				)
				fin := func(id string, at time.Time) jobs.Job {
					job := testJob(id, "k", at)
					job.State = jobs.StateSucceeded
					job.FinishedAt = &at
					return job
				}
				for i, id := range []string{"f1", "f2", "f3"} {
					require.NoError(t, capped.Create(context.Background(), fin(id, base.Add(time.Duration(i)*time.Minute))))
				}
				require.NoError(t, capped.Create(context.Background(), testJob("q1", "k", base)))
				_, err := capped.Get(context.Background(), "f1")
				assert.ErrorIs(t, err, jobs.ErrNotFound, "oldest finished evicted")
				_, err = capped.Get(context.Background(), "f3")
				assert.NoError(t, err)
				_, err = capped.Get(context.Background(), "q1")
				assert.NoError(t, err, "queued job survives the cap")
			},
		},
		{
			name: "retention expires finished jobs",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				now := base
				expiring := jobs.NewMemoryStore(
					jobs.WithRetention(time.Hour),
					jobs.WithMemoryClock(func() time.Time { return now }),
				)
				job := testJob("e1", "k", base)
				job.State = jobs.StateSucceeded
				finishedAt := base
				job.FinishedAt = &finishedAt
				require.NoError(t, expiring.Create(context.Background(), job))
				now = base.Add(2 * time.Hour)
				_, err := expiring.Get(context.Background(), "e1")
				assert.ErrorIs(t, err, jobs.ErrNotFound)
				_, err = expiring.Latest(context.Background(), "k")
				assert.ErrorIs(t, err, jobs.ErrNotFound, "latest never returns an expired job")
			},
		},
		{
			name: "concurrent create get update",
			run: func(t *testing.T, store *jobs.MemoryStore) {
				var wg sync.WaitGroup
				for i := range 50 {
					wg.Go(func() {
						job := testJob(strings.Repeat("x", 2)+string(rune('a'+i%26))+string(rune('0'+i/26)), "k", base)
						// ids above may collide across i buckets; uniqueness is not the point here
						_ = store.Create(context.Background(), job)
						_, _ = store.Get(context.Background(), job.ID)
						job.State = jobs.StateRunning
						_ = store.Update(context.Background(), job)
					})
				}
				wg.Wait()
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, jobs.NewMemoryStore())
		})
	}
}

func TestJobIDsUnique(t *testing.T) {
	seen := make(map[string]bool, 1000)
	for range 1000 {
		runner := jobs.NewRunner(jobs.NewMemoryStore())
		job, err := runner.Enqueue(context.Background(), jobs.Job{
			Kind: "k", BudgetSeconds: 60,
		}, func(context.Context) (json.RawMessage, *jobs.JobError) {
			return json.RawMessage(`{}`), nil
		})
		require.NoError(t, err)
		assert.Len(t, job.ID, 32)
		assert.False(t, seen[job.ID], "duplicate id %s", job.ID)
		seen[job.ID] = true
	}
	assert.Len(t, seen, 1000)
}

func TestRunner(t *testing.T) {
	tests := []struct {
		name    string
		setup   func() (*jobs.Runner, jobs.Store, jobs.Job, jobs.RunFunc)
		verify  func(t *testing.T, store jobs.Store, job jobs.Job)
		wantErr bool
	}{
		{
			name: "success keeps result bytes exactly",
			setup: func() (*jobs.Runner, jobs.Store, jobs.Job, jobs.RunFunc) {
				store := jobs.NewMemoryStore()
				runner := jobs.NewRunner(store)
				return runner, store, jobs.Job{Kind: "module_generate", BudgetSeconds: 30},
					func(context.Context) (json.RawMessage, *jobs.JobError) {
						return json.RawMessage(`{"project":{"name":"forum"}}`), nil
					}
			},
			verify: func(t *testing.T, _ jobs.Store, _ jobs.Job) {},
		},
		{
			name: "failure carries the job error",
			setup: func() (*jobs.Runner, jobs.Store, jobs.Job, jobs.RunFunc) {
				store := jobs.NewMemoryStore()
				runner := jobs.NewRunner(store)
				return runner, store, jobs.Job{Kind: "theme_generate", BudgetSeconds: 30},
					func(context.Context) (json.RawMessage, *jobs.JobError) {
						return nil, &jobs.JobError{Status: 500, Code: "generation_failed", Message: "nope", Details: json.RawMessage(`{"valid":false}`)}
					}
			},
			verify: func(t *testing.T, _ jobs.Store, _ jobs.Job) {},
		},
		{
			name: "panic becomes internal error",
			setup: func() (*jobs.Runner, jobs.Store, jobs.Job, jobs.RunFunc) {
				store := jobs.NewMemoryStore()
				runner := jobs.NewRunner(store)
				return runner, store, jobs.Job{Kind: "module_generate", BudgetSeconds: 30},
					func(context.Context) (json.RawMessage, *jobs.JobError) {
						panic("boom")
					}
			},
			verify: func(t *testing.T, _ jobs.Store, _ jobs.Job) {},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			runner, store, job, run := tt.setup()
			enqueued, err := runner.Enqueue(context.Background(), job, run)
			require.NoError(t, err)
			assert.Equal(t, jobs.StateQueued, enqueued.State)
			assert.Len(t, enqueued.ID, 32)

			wantState := jobs.StateSucceeded
			if strings.Contains(tt.name, "failure") || strings.Contains(tt.name, "panic") {
				wantState = jobs.StateFailed
			}
			finished := waitFor(t, store, enqueued.ID, wantState)
			assert.NotNil(t, finished.FinishedAt)
			switch tt.name {
			case "success keeps result bytes exactly":
				assert.Equal(t, `{"project":{"name":"forum"}}`, string(finished.Result))
				assert.Nil(t, finished.Error)
			case "failure carries the job error":
				require.NotNil(t, finished.Error)
				assert.Equal(t, "generation_failed", finished.Error.Code)
				assert.Equal(t, 500, finished.Error.Status)
				assert.Contains(t, string(finished.Error.Details), `"valid":false`)
			case "panic becomes internal error":
				require.NotNil(t, finished.Error)
				assert.Equal(t, "internal_error", finished.Error.Code)
				assert.Equal(t, 500, finished.Error.Status)
			}
			tt.verify(t, store, finished)
		})
	}
}

func TestRunnerQueueFullAndTimeout(t *testing.T) {
	t.Run("queue full leaves the store untouched", func(t *testing.T) {
		store := jobs.NewMemoryStore()
		slots := make(chan struct{}, 1)
		observerCalls := atomic.Int32{}
		runner := jobs.NewRunner(store,
			jobs.WithSlots(slots),
			jobs.WithQueueCap(1),
			jobs.WithObserver(func(jobs.Job) { observerCalls.Add(1) }),
		)
		release := make(chan struct{})
		block := func(context.Context) (json.RawMessage, *jobs.JobError) {
			<-release
			return json.RawMessage(`{}`), nil
		}
		first, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "k", BudgetSeconds: 30}, block)
		require.NoError(t, err)
		waitFor(t, store, first.ID, jobs.StateRunning)
		second, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "k", BudgetSeconds: 30}, block)
		require.NoError(t, err)
		_ = first
		_ = second

		_, err = runner.Enqueue(context.Background(), jobs.Job{Kind: "k", BudgetSeconds: 30}, block)
		require.ErrorIs(t, err, jobs.ErrQueueFull)

		running, waiting := runner.Stats()
		assert.Equal(t, 1, waiting, "one job still waits")

		close(release)
		waitFor(t, store, second.ID, jobs.StateSucceeded)
		_ = running
		assert.GreaterOrEqual(t, observerCalls.Load(), int32(2))
	})

	t.Run("queue wait timeout for build kind", func(t *testing.T) {
		store := jobs.NewMemoryStore()
		slots := make(chan struct{}, 1)
		runner := jobs.NewRunner(store, jobs.WithSlots(slots), jobs.WithQueueCap(4))
		release := make(chan struct{})
		block := func(context.Context) (json.RawMessage, *jobs.JobError) {
			<-release
			return json.RawMessage(`{}`), nil
		}
		holder, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "plugin_build", BudgetSeconds: 30}, block)
		require.NoError(t, err)
		waitFor(t, store, holder.ID, jobs.StateRunning)

		// BudgetSeconds is in whole seconds on the wire; use a 1s budget job by
		// enqueuing directly with a tiny wait through a second runner is not
		// possible, so assert the timeout error shape via the exported helper
		// behaviour: the waiting job must fail within its budget.
		waiting, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "plugin_build", BudgetSeconds: 1}, block)
		require.NoError(t, err)
		failed := waitFor(t, store, waiting.ID, jobs.StateFailed)
		require.NotNil(t, failed.Error)
		assert.Equal(t, "build_timeout", failed.Error.Code)
		assert.Equal(t, 503, failed.Error.Status)
		close(release)
		waitFor(t, store, holder.ID, jobs.StateSucceeded)
	})
}

func TestRunnerObserverOnceAndPanicContained(t *testing.T) {
	tests := []struct {
		name     string
		run      jobs.RunFunc
		wantCode string
	}{
		{
			name: "success",
			run: func(context.Context) (json.RawMessage, *jobs.JobError) {
				return json.RawMessage(`{}`), nil
			},
			wantCode: "",
		},
		{
			name: "failure",
			run: func(context.Context) (json.RawMessage, *jobs.JobError) {
				return nil, &jobs.JobError{Status: 500, Code: "generation_failed", Message: "x"}
			},
			wantCode: "generation_failed",
		},
		{
			name: "panicking observer is contained",
			run: func(context.Context) (json.RawMessage, *jobs.JobError) {
				return json.RawMessage(`{}`), nil
			},
			wantCode: "",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := jobs.NewMemoryStore()
			var calls atomic.Int32
			runner := jobs.NewRunner(store, jobs.WithObserver(func(jobs.Job) {
				calls.Add(1)
				if tt.name == "panicking observer is contained" {
					panic("observer boom")
				}
			}))
			job, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "module_generate", BudgetSeconds: 30}, tt.run)
			require.NoError(t, err)
			wantState := jobs.StateSucceeded
			if tt.wantCode != "" {
				wantState = jobs.StateFailed
			}
			finished := waitFor(t, store, job.ID, wantState)
			require.Eventually(t, func() bool { return calls.Load() == 1 }, 2*time.Second, 5*time.Millisecond)
			assert.Equal(t, int32(1), calls.Load())
			if tt.wantCode != "" {
				require.NotNil(t, finished.Error)
				assert.Equal(t, tt.wantCode, finished.Error.Code)
			}
		})
	}
}

func TestRunnerCancelledParentDoesNotStopJob(t *testing.T) {
	store := jobs.NewMemoryStore()
	runner := jobs.NewRunner(store)
	ctx, cancel := context.WithCancel(context.Background())
	release := make(chan struct{})
	job, err := runner.Enqueue(ctx, jobs.Job{Kind: "k", BudgetSeconds: 30}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		<-release
		if err := ctx.Err(); err != nil {
			return nil, &jobs.JobError{Status: 500, Code: "generation_failed", Message: "cancelled"}
		}
		return json.RawMessage(`{"ok":true}`), nil
	})
	require.NoError(t, err)
	cancel()
	time.Sleep(20 * time.Millisecond)
	close(release)
	finished := waitFor(t, store, job.ID, jobs.StateSucceeded)
	assert.Contains(t, string(finished.Result), `"ok":true`)
}

func TestRunnerDeadlineAndReporter(t *testing.T) {
	store := jobs.NewMemoryStore()
	runner := jobs.NewRunner(store)
	var deadlineOK atomic.Bool
	job, err := runner.Enqueue(context.Background(), jobs.Job{Kind: "k", BudgetSeconds: 30}, func(ctx context.Context) (json.RawMessage, *jobs.JobError) {
		if deadline, ok := ctx.Deadline(); ok && time.Until(deadline) > 0 && time.Until(deadline) <= 30*time.Second {
			deadlineOK.Store(true)
		}
		jobs.Report(ctx, jobs.StageDrafting, 0)
		jobs.Report(ctx, jobs.StageDrafting, 0)
		jobs.Report(ctx, jobs.StageRepairing, 1)
		return json.RawMessage(`{}`), nil
	})
	require.NoError(t, err)
	finished := waitFor(t, store, job.ID, jobs.StateSucceeded)
	assert.True(t, deadlineOK.Load())
	assert.Empty(t, finished.Stage, "stage clears on finish")
	assert.Equal(t, 1, finished.Attempt, "last reported attempt is kept")
}

func TestReportWithoutReporterIsNoop(t *testing.T) {
	assert.NotPanics(t, func() {
		jobs.Report(context.Background(), jobs.StageDrafting, 0)
		jobs.Report(context.TODO(), jobs.StageDrafting, 0)
	})
	_ = errors.New
}

func TestPrefersHeader(t *testing.T) {
	tests := []struct {
		name      string
		headers   []string
		wantAsync bool
		wantWait  bool
	}{
		{name: "none", wantAsync: false, wantWait: false},
		{name: "async", headers: []string{"respond-async"}, wantAsync: true},
		{name: "async case and params", headers: []string{"Respond-Async; foo=bar"}, wantAsync: true},
		{name: "wait", headers: []string{"wait"}, wantWait: true},
		{name: "both present", headers: []string{"wait, respond-async"}, wantAsync: true, wantWait: true},
		{name: "several headers", headers: []string{"wait", "respond-async"}, wantAsync: true, wantWait: true},
		{name: "other token", headers: []string{"handling=strict"}, wantAsync: false, wantWait: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			req := &http.Request{Header: http.Header{}}
			for _, h := range tt.headers {
				req.Header.Add("Prefer", h)
			}
			assert.Equal(t, tt.wantAsync, jobs.PrefersAsync(req))
			assert.Equal(t, tt.wantWait, jobs.PrefersWait(req))
		})
	}
}
