package client_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type scriptedJobHandler struct {
	mu         sync.Mutex
	postStatus int
	postBody   string
	polls      []struct {
		status int
		body   string
	}
	pollIndex int
	postDelay time.Duration
	pollTimes []time.Time
	gotPrefer string
	gotPaths  []string
}

func (h *scriptedJobHandler) ServeHTTP(w http.ResponseWriter, r *http.Request) {
	h.mu.Lock()
	defer h.mu.Unlock()
	h.gotPaths = append(h.gotPaths, r.Method+" "+r.URL.Path)
	w.Header().Set("Content-Type", "application/json")
	if r.Method == http.MethodPost {
		h.gotPrefer = r.Header.Get("Prefer")
		if h.postDelay > 0 {
			delay := h.postDelay
			h.mu.Unlock()
			time.Sleep(delay)
			h.mu.Lock()
		}
		w.WriteHeader(h.postStatus)
		_, _ = w.Write([]byte(h.postBody))
		return
	}
	h.pollTimes = append(h.pollTimes, time.Now())
	idx := h.pollIndex
	h.pollIndex++
	if idx >= len(h.polls) {
		idx = len(h.polls) - 1
	}
	poll := h.polls[idx]
	w.WriteHeader(poll.status)
	_, _ = w.Write([]byte(poll.body))
}

func jobStatusBody(state string) string {
	return fmt.Sprintf(`{"data":{"jobId":"abc123","job":{"kind":"module_generate","state":%q,"attempt":0,"createdAt":"2026-12-13T10:00:00Z","budgetSeconds":300}},"error":null,"meta":{"timestamp":"2026-12-13T10:00:00Z"}}`, state)
}

func TestClient_GenerateModuleAsyncJob(t *testing.T) {
	accepted := `{"data":{"jobId":"abc123","state":"queued"},"error":null}`
	succeeded := `{"data":{"jobId":"abc123","job":{"kind":"module_generate","state":"succeeded","attempt":0,"createdAt":"2026-12-13T10:00:00Z","budgetSeconds":300,"result":{"project":{"name":"forum"},"validation":{"valid":true,"findings":[]}}}},"error":null,"meta":{"timestamp":"2026-12-13T10:00:01Z"}}`
	failed := `{"data":{"jobId":"abc123","job":{"kind":"module_generate","state":"failed","attempt":2,"createdAt":"2026-12-13T10:00:00Z","budgetSeconds":300,"error":{"status":500,"code":"generation_failed","message":"Failed to generate module","details":{"valid":false,"findings":[{"rule":"module-go-parse","severity":"error","message":"does not parse"}]}}}},"error":null}`

	tests := []struct {
		name       string
		postStatus int
		postBody   string
		polls      []struct {
			status int
			body   string
		}
		ctxTimeout time.Duration
		wantName   string
		wantCode   string
		wantStatus int
		wantPend   bool
	}{
		{
			name:       "success - 202 then running then succeeded",
			postStatus: http.StatusAccepted,
			postBody:   accepted,
			polls: []struct {
				status int
				body   string
			}{
				{http.StatusOK, jobStatusBody("running")},
				{http.StatusOK, succeeded},
			},
			wantName: "forum",
		},
		{
			name:       "failure - failed job carries details",
			postStatus: http.StatusAccepted,
			postBody:   accepted,
			polls: []struct {
				status int
				body   string
			}{
				{http.StatusOK, failed},
			},
			wantCode:   "generation_failed",
			wantStatus: http.StatusInternalServerError,
		},
		{
			name:       "error - 404 on first poll",
			postStatus: http.StatusAccepted,
			postBody:   accepted,
			polls: []struct {
				status int
				body   string
			}{
				{http.StatusNotFound, `{"error":{"code":"not_found","message":"Generation job not found"}}`},
			},
			wantCode:   "not_found",
			wantStatus: http.StatusNotFound,
		},
		{
			name:       "success - 429 poll is transient",
			postStatus: http.StatusAccepted,
			postBody:   accepted,
			polls: []struct {
				status int
				body   string
			}{
				{http.StatusTooManyRequests, `{"error":{"code":"RATE_LIMITED","message":"slow down"}}`},
				{http.StatusOK, succeeded},
			},
			wantName: "forum",
		},
		{
			name:       "pending - deadline passes while running",
			postStatus: http.StatusAccepted,
			postBody:   accepted,
			polls: []struct {
				status int
				body   string
			}{
				{http.StatusOK, jobStatusBody("running")},
			},
			ctxTimeout: 100 * time.Millisecond,
			wantPend:   true,
		},
		{
			name:       "error - 202 without job id",
			postStatus: http.StatusAccepted,
			postBody:   `{"data":{"state":"queued"},"error":null}`,
			wantCode:   "VALIDATION_ERROR",
			wantStatus: http.StatusAccepted,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &scriptedJobHandler{postStatus: tt.postStatus, postBody: tt.postBody, polls: tt.polls}
			srv := httptest.NewServer(h)
			defer srv.Close()
			c, err := client.New(srv.URL, "lesstruct_a1b2c3d4e5f6_<secret>")
			require.NoError(t, err)

			ctx := context.Background()
			if tt.ctxTimeout > 0 {
				var cancel context.CancelFunc
				ctx, cancel = context.WithTimeout(ctx, tt.ctxTimeout)
				defer cancel()
			}
			data, _, err := c.GenerateModule(ctx, client.GenerateModuleRequest{Description: "A forum"})

			if tt.wantPend {
				var pending *client.PendingJobError
				require.ErrorAs(t, err, &pending)
				assert.Equal(t, "abc123", pending.JobID)
				assert.Equal(t, "module_generate", pending.Kind)
				assert.Equal(t, "running", pending.State)
				assert.True(t, strings.Contains(pending.StatusPath, "/api/v1/modgen/generate/status/abc123"))
				assert.True(t, errors.Is(err, context.DeadlineExceeded))
				return
			}
			if tt.wantCode != "" {
				require.Error(t, err)
				var apiErr *client.APIError
				require.ErrorAs(t, err, &apiErr)
				assert.Equal(t, tt.wantCode, apiErr.Code)
				assert.Equal(t, tt.wantStatus, apiErr.StatusCode)
				assert.Contains(t, string(apiErr.Details), "") // details may be empty except failure case below
				if tt.wantStatus == http.StatusInternalServerError {
					assert.Contains(t, string(apiErr.Details), "does not parse")
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, "respond-async", h.gotPrefer)
			var payload struct {
				Project struct {
					Name string `json:"name"`
				} `json:"project"`
			}
			require.NoError(t, json.Unmarshal(data, &payload))
			assert.Equal(t, tt.wantName, payload.Project.Name)
			assert.Contains(t, h.gotPaths, "GET /api/v1/modgen/generate/status/abc123")
		})
	}
}

func TestClient_GenerateStatusPaths(t *testing.T) {
	tests := []struct {
		name     string
		call     func(c *client.Client) error
		wantPath string
		wantErr  bool
	}{
		{
			name: "module by id",
			call: func(c *client.Client) error {
				_, _, err := c.ModuleGenerateStatus(context.Background(), "abc123")
				return err
			},
			wantPath: "GET /api/v1/modgen/generate/status/abc123",
		},
		{
			name: "theme latest",
			call: func(c *client.Client) error {
				_, _, err := c.ThemeGenerateStatus(context.Background(), "")
				return err
			},
			wantPath: "GET /api/v1/themegen/generate/status",
		},
		{
			name: "plugin build by id",
			call: func(c *client.Client) error {
				_, _, err := c.PluginBuildStatus(context.Background(), "my-plugin", "abc123")
				return err
			},
			wantPath: "GET /api/v1/plugingen/projects/my-plugin/build/status/abc123",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			h := &scriptedJobHandler{
				postStatus: http.StatusOK,
				postBody:   `{"data":{}}`,
				polls: []struct {
					status int
					body   string
				}{{http.StatusOK, `{"data":{"jobId":"abc123","job":{"state":"succeeded"}}}`}},
			}
			srv := httptest.NewServer(h)
			defer srv.Close()
			c, err := client.New(srv.URL, "lesstruct_a1b2c3d4e5f6_<secret>")
			require.NoError(t, err)
			require.Equal(t, tt.wantErr, tt.call(c) != nil)
			assert.Contains(t, h.gotPaths, tt.wantPath)
		})
	}
}

func TestClient_GenerateModuleSlowStartUsesBudgetTimeout(t *testing.T) {
	accepted := `{"data":{"jobId":"abc123","state":"queued"},"error":null}`
	succeeded := `{"data":{"jobId":"abc123","job":{"kind":"module_generate","state":"succeeded","attempt":0,"createdAt":"2026-12-13T10:00:00Z","budgetSeconds":300,"result":{"project":{"name":"forum"},"validation":{"valid":true,"findings":[]}}}},"error":null,"meta":{}}`
	h := &scriptedJobHandler{
		postStatus: http.StatusAccepted,
		postBody:   accepted,
		postDelay:  200 * time.Millisecond,
		polls: []struct {
			status int
			body   string
		}{{http.StatusOK, succeeded}},
	}
	srv := httptest.NewServer(h)
	defer srv.Close()

	// The shared client times out at 50ms; the start request must outlive
	// it (an older server waits for the whole generation there).
	c, err := client.NewWithClient(srv.URL, "lesstruct_a1b2c3d4e5f6_<secret>", &http.Client{Timeout: 50 * time.Millisecond})
	require.NoError(t, err)

	data, _, err := c.GenerateModule(context.Background(), client.GenerateModuleRequest{Description: "A forum"})
	require.NoError(t, err)
	var payload struct {
		Project struct {
			Name string `json:"name"`
		} `json:"project"`
	}
	require.NoError(t, json.Unmarshal(data, &payload))
	assert.Equal(t, "forum", payload.Project.Name)
}

func TestClient_GenerateModuleUnknownState(t *testing.T) {
	h := &scriptedJobHandler{
		postStatus: http.StatusAccepted,
		postBody:   `{"data":{"jobId":"abc123","state":"queued"},"error":null}`,
		polls: []struct {
			status int
			body   string
		}{{http.StatusOK, jobStatusBody("cancelled")}},
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := client.New(srv.URL, "lesstruct_a1b2c3d4e5f6_<secret>")
	require.NoError(t, err)

	_, _, err = c.GenerateModule(context.Background(), client.GenerateModuleRequest{Description: "A forum"})
	require.Error(t, err)
	var apiErr *client.APIError
	require.ErrorAs(t, err, &apiErr)
	assert.Equal(t, "VALIDATION_ERROR", apiErr.Code)
	assert.Contains(t, apiErr.Message, "cancelled")
}

func TestClient_GenerateModulePollTiming(t *testing.T) {
	h := &scriptedJobHandler{
		postStatus: http.StatusAccepted,
		postBody:   `{"data":{"jobId":"abc123","state":"queued"},"error":null}`,
		polls: []struct {
			status int
			body   string
		}{
			{http.StatusOK, jobStatusBody("running")},
			{http.StatusOK, jobStatusBody("running")},
			{http.StatusOK, `{"data":{"jobId":"abc123","job":{"kind":"module_generate","state":"succeeded","attempt":0,"createdAt":"2026-12-13T10:00:00Z","budgetSeconds":300,"result":{"project":{"name":"forum"}}}}}`},
		},
	}
	srv := httptest.NewServer(h)
	defer srv.Close()
	c, err := client.New(srv.URL, "lesstruct_a1b2c3d4e5f6_<secret>")
	require.NoError(t, err)

	_, _, err = c.GenerateModule(context.Background(), client.GenerateModuleRequest{Description: "A forum"})
	require.NoError(t, err)
	require.Len(t, h.pollTimes, 3)
	// First poll is immediate, then 1s, then 2s (loose bounds for CI load).
	assert.Less(t, h.pollTimes[1].Sub(h.pollTimes[0]), 2*time.Second)
	assert.GreaterOrEqual(t, h.pollTimes[1].Sub(h.pollTimes[0]), 800*time.Millisecond)
	assert.GreaterOrEqual(t, h.pollTimes[2].Sub(h.pollTimes[1]), 1600*time.Millisecond)
	assert.Less(t, h.pollTimes[2].Sub(h.pollTimes[1]), 4*time.Second)
}
