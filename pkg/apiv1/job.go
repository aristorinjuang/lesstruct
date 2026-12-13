package client

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"time"
)

const (
	// jobPollMinInterval is the first delay between status polls.
	jobPollMinInterval = time.Second
	// jobPollMaxInterval caps the backoff between status polls.
	jobPollMaxInterval = 3 * time.Second
	// jobMaxTransientFailures bounds consecutive retryable poll failures
	// before the last error is returned.
	jobMaxTransientFailures = 5
	// jobStateQueued mirrors the server's queued job state.
	jobStateQueued = "queued"
	// jobStateRunning mirrors the server's running job state.
	jobStateRunning = "running"
	// jobStateSucceeded mirrors the server's succeeded job state.
	jobStateSucceeded = "succeeded"
	// jobStateFailed mirrors the server's failed job state.
	jobStateFailed = "failed"
)

// jobStart is the data object of a 202 generation answer.
type jobStart struct {
	JobID string `json:"jobId"`
	State string `json:"state"`
}

// jobStatusData is the data object of a generation status answer.
type jobStatusData struct {
	JobID string          `json:"jobId"`
	Job   GenerationJob   `json:"job"`
	Queue json.RawMessage `json:"queue,omitempty"`
}

// pollDelay returns the backoff before poll attempt (0-based waits grow
// 1s, 2s, then 3s).
func pollDelay(attempt int) time.Duration {
	switch {
	case attempt <= 0:
		return jobPollMinInterval
	case attempt == 1:
		return 2 * jobPollMinInterval
	default:
		return jobPollMaxInterval
	}
}

// isJobFatalStatus reports whether a poll error ends polling at once.
func isJobFatalStatus(err error) bool {
	var apiErr *APIError
	if !errors.As(err, &apiErr) {
		return false
	}
	switch apiErr.StatusCode {
	case http.StatusUnauthorized, http.StatusForbidden, http.StatusNotFound:
		return true
	default:
		return false
	}
}

// JobErrorInfo is the failure a generation job carries, mirroring the
// server's job error object.
type JobErrorInfo struct {
	Status  int             `json:"status"`
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

// Usage returns the token usage carried in the failure details, and whether
// the details carried usage at all. A failed generation still reports the
// tokens its model calls spent.
func (e *JobErrorInfo) Usage() (TokenUsage, bool) {
	if e == nil {
		return TokenUsage{}, false
	}
	return DataUsage(e.Details)
}

// GenerationJob mirrors the server's job object for a generation or build.
type GenerationJob struct {
	Kind          string          `json:"kind"`
	State         string          `json:"state"`
	Stage         string          `json:"stage,omitempty"`
	Attempt       int             `json:"attempt"`
	CreatedAt     string          `json:"createdAt"`
	StartedAt     string          `json:"startedAt,omitempty"`
	FinishedAt    string          `json:"finishedAt,omitempty"`
	BudgetSeconds int             `json:"budgetSeconds"`
	Result        json.RawMessage `json:"result,omitempty"`
	Error         *JobErrorInfo   `json:"error,omitempty"`
}

// Usage returns the token usage carried in the job's result, and whether
// the result carried usage at all.
func (j GenerationJob) Usage() (TokenUsage, bool) {
	return DataUsage(j.Result)
}

// PendingJobError reports that the caller's deadline passed while a
// generation job was still running server-side. The job keeps running and
// its result remains available at StatusPath.
type PendingJobError struct {
	JobID      string
	Kind       string
	State      string
	StatusPath string
	Err        error
}

// Error implements the error interface.
func (e *PendingJobError) Error() string {
	return fmt.Sprintf("job %s (%s) is still %s; it keeps running on the server — poll GET %s", e.JobID, e.Kind, e.State, e.StatusPath)
}

// Unwrap returns the context error that ended the wait.
func (e *PendingJobError) Unwrap() error {
	return e.Err
}

// getJobStatus fetches and decodes one status answer.
func (c *Client) getJobStatus(ctx context.Context, path string) (jobStatusData, json.RawMessage, error) {
	data, meta, err := c.do(ctx, http.MethodGet, path, nil, nil)
	if err != nil {
		return jobStatusData{}, nil, err
	}
	var status jobStatusData
	if err := json.Unmarshal(data, &status); err != nil {
		return jobStatusData{}, nil, &APIError{Code: "VALIDATION_ERROR", Message: fmt.Sprintf("decode job status: %s", err)}
	}
	return status, meta, nil
}

// runJob starts a generation job with Prefer: respond-async and polls
// until it ends. A plain 200 (an older server, or a caller that did not
// ask) is returned at once as the final answer. The budget bounds the
// whole call when the caller's context carries no earlier deadline.
func (c *Client) runJob(
	ctx context.Context,
	startPath string,
	body any,
	kind string,
	statusPath func(jobID string) string,
	budget time.Duration,
) (json.RawMessage, json.RawMessage, error) {
	if _, hasDeadline := ctx.Deadline(); !hasDeadline && budget > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, budget)
		defer cancel()
	}

	var reader io.Reader
	contentType := ""
	if body != nil {
		encoded, err := json.Marshal(body)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal request body: %w", err)
		}
		reader = bytes.NewReader(encoded)
		contentType = "application/json"
	}
	// The start request gets the budget as its per-request timeout: an
	// older server ignores Prefer and waits for the whole generation, so
	// the shared 30s client timeout would cut it short. Polls stay on the
	// shared client because each one is short.
	startClient := c.http
	if budget > 0 {
		cloned := *c.http
		cloned.Timeout = budget
		if cloned.CheckRedirect == nil {
			cloned.CheckRedirect = redirectPolicy
		}
		startClient = &cloned
	}
	data, meta, status, err := c.doRequestFull(startClient, ctx, http.MethodPost, startPath, nil, contentType, reader, map[string]string{
		"Prefer": "respond-async",
	})
	if err != nil {
		return nil, nil, err
	}
	if status != http.StatusAccepted {
		return data, meta, nil
	}
	var start jobStart
	if err := json.Unmarshal(data, &start); err != nil || start.JobID == "" {
		return nil, nil, &APIError{
			StatusCode: http.StatusAccepted,
			Code:       "VALIDATION_ERROR",
			Message:    "server returned 202 without a jobId",
		}
	}

	jobID := start.JobID
	state := start.State
	if state == "" {
		state = jobStateQueued
	}
	transient := 0
	for attempt := 0; ; attempt++ {
		statusData, statusMeta, pollErr := c.getJobStatus(ctx, statusPath(jobID))
		if pollErr != nil {
			if ctx.Err() != nil {
				return nil, nil, &PendingJobError{JobID: jobID, Kind: kind, State: state, StatusPath: statusPath(jobID), Err: ctx.Err()}
			}
			if isJobFatalStatus(pollErr) {
				return nil, nil, pollErr
			}
			transient++
			if transient >= jobMaxTransientFailures {
				return nil, nil, pollErr
			}
		} else {
			transient = 0
			state = statusData.Job.State
			switch statusData.Job.State {
			case jobStateSucceeded:
				return statusData.Job.Result, statusMeta, nil
			case jobStateFailed:
				if statusData.Job.Error != nil {
					jobErr := statusData.Job.Error
					return nil, nil, &APIError{
						StatusCode: jobErr.Status,
						Code:       jobErr.Code,
						Message:    jobErr.Message,
						Details:    jobErr.Details,
					}
				}
				return nil, nil, &APIError{StatusCode: http.StatusInternalServerError, Code: "generation_failed", Message: "generation failed"}
			case jobStateQueued, jobStateRunning:
				// keep polling
			default:
				return nil, nil, &APIError{
					StatusCode: http.StatusOK,
					Code:       "VALIDATION_ERROR",
					Message:    fmt.Sprintf("unknown generation job state %q", statusData.Job.State),
				}
			}
		}

		timer := time.NewTimer(pollDelay(attempt))
		select {
		case <-ctx.Done():
			timer.Stop()
			return nil, nil, &PendingJobError{JobID: jobID, Kind: kind, State: state, StatusPath: statusPath(jobID), Err: ctx.Err()}
		case <-timer.C:
		}
	}
}

// ModuleGenerateStatus sends GET /api/v1/modgen/generate/status/{jobId}
// (or the latest-job status when jobID is empty) and returns the decoded
// data and meta payloads.
func (c *Client) ModuleGenerateStatus(ctx context.Context, jobID string) (json.RawMessage, json.RawMessage, error) {
	path := "/api/v1/modgen/generate/status"
	if jobID != "" {
		path += "/" + jobID
	}
	return c.do(ctx, http.MethodGet, path, nil, nil)
}

// ThemeGenerateStatus sends GET /api/v1/themegen/generate/status/{jobId}
// (or the latest-job status when jobID is empty).
func (c *Client) ThemeGenerateStatus(ctx context.Context, jobID string) (json.RawMessage, json.RawMessage, error) {
	path := "/api/v1/themegen/generate/status"
	if jobID != "" {
		path += "/" + jobID
	}
	return c.do(ctx, http.MethodGet, path, nil, nil)
}

// PluginGenerateStatus sends GET /api/v1/plugingen/generate/status/{jobId}
// (or the latest-job status when jobID is empty).
func (c *Client) PluginGenerateStatus(ctx context.Context, jobID string) (json.RawMessage, json.RawMessage, error) {
	path := "/api/v1/plugingen/generate/status"
	if jobID != "" {
		path += "/" + jobID
	}
	return c.do(ctx, http.MethodGet, path, nil, nil)
}

// PluginBuildStatus sends GET /api/v1/plugingen/projects/{name}/build/status/{jobId}.
func (c *Client) PluginBuildStatus(ctx context.Context, name, jobID string) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/plugingen/projects/%s/build/status/%s", name, jobID), nil, nil)
}
