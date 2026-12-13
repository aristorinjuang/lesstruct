package jobs

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
)

const (
	// defaultQueueCap bounds how many jobs may wait for a slot.
	defaultQueueCap = 8
)

// queueTimeoutError builds the failure a job carries when it waited a full
// budget for a slot. Build jobs get build_timeout; everything else gets
// generation_timeout.
func queueTimeoutError(kind string) *JobError {
	if strings.HasSuffix(kind, "_build") || kind == "build" {
		return &JobError{
			Status:  503,
			Code:    "build_timeout",
			Message: "Plugin build timed out waiting for a free slot",
		}
	}
	return &JobError{
		Status:  503,
		Code:    "generation_timeout",
		Message: "Generation timed out waiting for a free slot",
	}
}

// panicError builds the failure a job carries when its work panicked.
func panicError() *JobError {
	return &JobError{
		Status:  500,
		Code:    "internal_error",
		Message: "Internal error",
	}
}

// RunnerOption configures a Runner.
type RunnerOption func(*Runner)

// WithSlots bounds parallel runs on the given channel (the same channel
// the synchronous wait path acquires). A nil channel means no limit.
func WithSlots(slots chan struct{}) RunnerOption {
	return func(r *Runner) {
		r.slots = slots
	}
}

// WithQueueCap bounds how many jobs may wait for a slot before Enqueue
// refuses with ErrQueueFull. Non-positive values select the default.
func WithQueueCap(n int) RunnerOption {
	return func(r *Runner) {
		if n > 0 {
			r.queueCap = n
		}
	}
}

// WithLogger installs the runner's printf-style logger. Without one the
// kernel's default stderr logger is used.
func WithLogger(logger kernel.Logger) RunnerOption {
	return func(r *Runner) {
		if logger != nil {
			r.logger = logger
		}
	}
}

// WithObserver installs a callback invoked exactly once when a job ends,
// with the finished job. Metering hosts subscribe here instead of
// measuring responses.
func WithObserver(observe func(Job)) RunnerOption {
	return func(r *Runner) {
		r.observer = observe
	}
}

// WithClock installs the runner's clock (tests).
func WithClock(now func() time.Time) RunnerOption {
	return func(r *Runner) {
		if now != nil {
			r.now = now
		}
	}
}

// Runner executes jobs concurrently, bounded by a slot channel and a queue
// cap, detached from the caller's context.
type Runner struct {
	store    Store
	slots    chan struct{}
	queueCap int
	logger   kernel.Logger
	observer func(Job)
	now      func() time.Time

	mu      sync.Mutex
	waiting int
	running int
}

// budgetOf returns the job's run budget, or 0 when unset (no deadline).
func (r *Runner) budgetOf(job Job) time.Duration {
	if job.BudgetSeconds <= 0 {
		return 0
	}
	return time.Duration(job.BudgetSeconds) * time.Second
}

// setWaiting adjusts the waiting count by delta.
func (r *Runner) setWaiting(delta int) {
	r.mu.Lock()
	r.waiting += delta
	r.mu.Unlock()
}

// setRunning adjusts the running count by delta.
func (r *Runner) setRunning(delta int) {
	r.mu.Lock()
	r.running += delta
	r.mu.Unlock()
}

// finish writes the terminal state, notifies the observer, and returns the
// finished job.
func (r *Runner) finish(ctx context.Context, job Job, result json.RawMessage, jobErr *JobError) Job {
	// Reporter updates land in the store from the run goroutine; re-read so
	// the last reported stage/attempt survive (stage is cleared below,
	// attempt is kept).
	if current, err := r.store.Get(ctx, job.ID); err == nil {
		job = current
	}
	finishedAt := r.now()
	job.FinishedAt = &finishedAt
	job.Stage = ""
	if jobErr != nil {
		job.State = StateFailed
		job.Error = jobErr
		job.Result = nil
	} else {
		job.State = StateSucceeded
		job.Result = result
		job.Error = nil
	}
	if err := r.store.Update(ctx, cloneJob(job)); err != nil && !errors.Is(err, ErrNotFound) {
		r.logger.Error("jobs: failed to store finished job %s: %v", job.ID, err)
	}
	if r.observer != nil {
		r.notify(job)
	}
	return job
}

// notify calls the observer, containing a panic.
func (r *Runner) notify(job Job) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.logger.Error("jobs: observer for job %s panicked: %v", job.ID, recovered)
		}
	}()
	r.observer(cloneJob(job))
}

// runJob executes one job: wait for a slot, run, finish. It is the goroutine
// body started by Enqueue.
func (r *Runner) runJob(ctx context.Context, job Job, run RunFunc) {
	budget := r.budgetOf(job)
	acquired := false
	if r.slots != nil {
		if budget > 0 {
			timer := time.NewTimer(budget)
			select {
			case r.slots <- struct{}{}:
				timer.Stop()
				acquired = true
			case <-timer.C:
				r.setWaiting(-1)
				r.finish(ctx, job, nil, queueTimeoutError(job.Kind))
				return
			}
		} else {
			r.slots <- struct{}{}
			acquired = true
		}
	}
	r.setWaiting(-1)
	r.setRunning(1)
	defer r.setRunning(-1)

	startedAt := r.now()
	job.StartedAt = &startedAt
	job.State = StateRunning
	if err := r.store.Update(ctx, cloneJob(job)); err != nil {
		r.logger.Error("jobs: failed to mark job %s running: %v", job.ID, err)
	}

	runCtx := context.WithoutCancel(ctx)
	var cancel context.CancelFunc
	if budget > 0 {
		runCtx, cancel = context.WithTimeout(runCtx, budget)
		defer cancel()
	}
	runCtx = WithReporter(runCtx, r.reporterFor(job))

	result, jobErr := r.call(run, runCtx, job)
	if acquired {
		// Release before the terminal state becomes visible, so a caller
		// that observes the finished job can immediately take the slot.
		<-r.slots
	}
	r.finish(ctx, job, result, jobErr)
}

// reporterFor builds the stage reporter for one job. It runs on the job
// goroutine only; the mutex guards the de-duplication snapshot.
func (r *Runner) reporterFor(job Job) func(stage string, attempt int) {
	var mu sync.Mutex
	lastStage := ""
	lastAttempt := -1
	return func(stage string, attempt int) {
		mu.Lock()
		if stage == lastStage && attempt == lastAttempt {
			mu.Unlock()
			return
		}
		lastStage = stage
		lastAttempt = attempt
		mu.Unlock()
		current, err := r.store.Get(context.Background(), job.ID)
		if err != nil {
			return
		}
		current.Stage = stage
		current.Attempt = attempt
		if err := r.store.Update(context.Background(), current); err != nil {
			r.logger.Error("jobs: failed to report stage for job %s: %v", job.ID, err)
		}
	}
}

// call invokes run, converting a panic into the internal_error failure.
func (r *Runner) call(run RunFunc, ctx context.Context, job Job) (result json.RawMessage, jobErr *JobError) {
	defer func() {
		if recovered := recover(); recovered != nil {
			r.logger.Error("jobs: job %s (%s) panicked: %v", job.ID, job.Kind, recovered)
			result = nil
			jobErr = panicError()
		}
	}()
	return run(ctx)
}

// Stats returns the number of running and waiting jobs. Running counts the
// slots in use when a slot channel bounds the runner, so work started on
// the synchronous path is included.
func (r *Runner) Stats() (running, waiting int) {
	r.mu.Lock()
	waiting = r.waiting
	running = r.running
	r.mu.Unlock()
	if r.slots != nil {
		running = len(r.slots)
	}
	return running, waiting
}

// Enqueue records the job as queued and starts it on a goroutine. The
// job's Kind and BudgetSeconds come from the caller; the id, state and
// creation time are filled in. ErrQueueFull is returned (and nothing is
// stored) when the queue is at its cap.
func (r *Runner) Enqueue(ctx context.Context, job Job, run RunFunc) (Job, error) {
	if run == nil {
		run = func(context.Context) (json.RawMessage, *JobError) {
			return nil, panicError()
		}
	}
	job.ID = newID()
	job.State = StateQueued
	job.CreatedAt = r.now()
	job.StartedAt = nil
	job.FinishedAt = nil
	job.Result = nil
	job.Error = nil
	job.Stage = ""

	r.mu.Lock()
	if r.waiting >= r.queueCap {
		r.mu.Unlock()
		return Job{}, ErrQueueFull
	}
	r.waiting++
	r.mu.Unlock()

	if err := r.store.Create(ctx, cloneJob(job)); err != nil {
		r.setWaiting(-1)
		return Job{}, err
	}
	go r.runJob(context.WithoutCancel(ctx), job, run)
	return cloneJob(job), nil
}

// NewRunner builds a Runner over store. Defaults: queue cap 8, no slot
// limit, the kernel's stderr logger.
func NewRunner(store Store, opts ...RunnerOption) *Runner {
	r := &Runner{
		store:    store,
		queueCap: defaultQueueCap,
		logger:   kernel.DefaultLogger(),
		now:      time.Now,
	}
	for _, opt := range opts {
		opt(r)
	}
	return r
}
