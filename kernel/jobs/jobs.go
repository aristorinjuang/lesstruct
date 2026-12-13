// Package jobs is the kernel's background-job vocabulary: a job record, a
// replaceable store, and a runner that executes work detached from the HTTP
// request that started it. The AI generators (module, theme, plugin and the
// plugin build) run through it so no request stays open while a model call
// is in flight.
package jobs

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/http"
	"slices"
	"strings"
	"time"
)

const (
	// StateQueued means the job is waiting for a free slot.
	StateQueued State = "queued"
	// StateRunning means the job holds a slot and is executing.
	StateRunning State = "running"
	// StateSucceeded means the job finished and carries a result.
	StateSucceeded State = "succeeded"
	// StateFailed means the job finished with an error.
	StateFailed State = "failed"

	// StageDrafting is the first model call of a generation.
	StageDrafting = "drafting"
	// StageValidating is a validation pass over a draft or a repair.
	StageValidating = "validating"
	// StageRepairing is a model call that repairs a failing draft.
	StageRepairing = "repairing"
	// StageInstalling persists a validated result.
	StageInstalling = "installing"
	// StageCompiling is the TinyGo compile of a plugin build.
	StageCompiling = "compiling"
)

var (
	// ErrNotFound reports that no job with the requested id exists (any more).
	ErrNotFound = errors.New("jobs: job not found")
	// ErrQueueFull reports that the runner already holds its cap of waiting jobs.
	ErrQueueFull = errors.New("jobs: queue is full")
)

// reporterKey is the context key carrying a stage reporter.
type reporterKey struct{}

// reporter is the stage-reporting callback attached to a run context.
type reporter func(stage string, attempt int)

// newID returns a 32-character hex job id from crypto/rand.
func newID() string {
	b := make([]byte, 16)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}

// cloneJob deep-copies a job so callers never share its slices or pointers
// with the store.
func cloneJob(job Job) Job {
	out := job
	out.StartedAt = cloneTime(job.StartedAt)
	out.FinishedAt = cloneTime(job.FinishedAt)
	out.Result = slices.Clone(job.Result)
	if job.Error != nil {
		errCopy := *job.Error
		errCopy.Details = slices.Clone(job.Error.Details)
		out.Error = &errCopy
	}
	return out
}

// cloneTime copies a *time.Time, preserving nil.
func cloneTime(t *time.Time) *time.Time {
	if t == nil {
		return nil
	}
	out := *t
	return &out
}

// finished reports whether the job reached a terminal state.
func finished(job Job) bool {
	return job.State == StateSucceeded || job.State == StateFailed
}

// prefers reports whether any Prefer header value carries the token. Values
// are case-insensitive, comma-separated, and may carry parameters.
func prefers(r *http.Request, token string) bool {
	if r == nil {
		return false
	}
	for _, value := range r.Header.Values("Prefer") {
		for part := range strings.SplitSeq(value, ",") {
			name, _, _ := strings.Cut(part, ";")
			if strings.EqualFold(strings.TrimSpace(name), token) {
				return true
			}
		}
	}
	return false
}

// State is the lifecycle state of a job.
type State string

// JobError is the failure a job carries: the HTTP status, code, message and
// details the synchronous handler would have sent for the same failure.
type JobError struct {
	Status  int             `json:"status"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

// Job is one background unit of work. It is a value: the store and the
// runner hand out copies, never shared pointers.
type Job struct {
	ID            string          `json:"-"`
	Kind          string          `json:"kind"`
	State         State           `json:"state"`
	Stage         string          `json:"stage,omitempty"`
	Attempt       int             `json:"attempt"`
	CreatedAt     time.Time       `json:"createdAt"`
	StartedAt     *time.Time      `json:"startedAt,omitempty"`
	FinishedAt    *time.Time      `json:"finishedAt,omitempty"`
	BudgetSeconds int             `json:"budgetSeconds"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         *JobError       `json:"error,omitempty"`
}

// Store persists job records. A host running several instances can supply
// its own implementation; MemoryStore is the default.
type Store interface {
	Create(ctx context.Context, job Job) error
	Get(ctx context.Context, id string) (Job, error)
	Latest(ctx context.Context, kind string) (Job, error)
	Update(ctx context.Context, job Job) error
}

// RunFunc executes a job. It returns the result bytes (today's data object,
// marshalled) on success, or the failure the job should carry.
type RunFunc func(ctx context.Context) (json.RawMessage, *JobError)

// WithReporter attaches a stage reporter to ctx. The runner attaches one to
// every run context; work that reports stages calls Report.
func WithReporter(ctx context.Context, report func(stage string, attempt int)) context.Context {
	if report == nil {
		return ctx
	}
	return context.WithValue(ctx, reporterKey{}, reporter(report))
}

// Report records progress on the job running under ctx. Without a reporter
// it does nothing, so shared generation code need not know whether it runs
// as a job.
func Report(ctx context.Context, stage string, attempt int) {
	if ctx == nil {
		return
	}
	if report, ok := ctx.Value(reporterKey{}).(reporter); ok && report != nil {
		report(stage, attempt)
	}
}

// PrefersAsync reports whether the request asks for the asynchronous
// (respond-async) answer.
func PrefersAsync(r *http.Request) bool {
	return prefers(r, "respond-async")
}

// PrefersWait reports whether the request asks to wait for the final answer.
func PrefersWait(r *http.Request) bool {
	return prefers(r, "wait")
}
