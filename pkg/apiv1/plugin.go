package client

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"time"
)

// PluginGenerateTimeout bounds one plugin generation run end to end. The run
// includes the repair loop, so it cannot share the default 30s client
// timeout. Thirty-five minutes covers one full first attempt plus its
// doubled-budget retry at the server's slowest sizing (655s + 1310s =
// 1965s at the default 100 tokens/second windows) with headroom; longer
// repair chains surface as a PendingJobError naming the still-running job.
// A caller-supplied context deadline still wins.
const PluginGenerateTimeout = 35 * time.Minute

// GeneratePluginRequest is the agent plugin-generate payload. It mirrors the
// {description, language, hooks, capabilities} contract documented in
// docs/api-reference.md — the client hard-codes it (it cannot import the
// server's DTO types). Empty language means go.
type GeneratePluginRequest struct {
	Description  string   `json:"description"`
	Language     string   `json:"language,omitempty"`
	Hooks        []string `json:"hooks,omitempty"`
	Capabilities []string `json:"capabilities,omitempty"`
}

// GeneratePlugin sends POST /api/v1/plugingen/generate and returns the decoded
// data ({project, validation}) and meta payloads, or an *APIError on failure.
// It asks for the asynchronous answer and polls until the job ends; an
// older server that answers 200 directly is returned as the final result.
func (c *Client) GeneratePlugin(
	ctx context.Context,
	req GeneratePluginRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.runJob(ctx, "/api/v1/plugingen/generate", req, "plugin_generate", func(jobID string) string {
		return "/api/v1/plugingen/generate/status/" + jobID
	}, PluginGenerateTimeout)
}

// RevisePluginRequest is the agent plugin-revise payload: the owner's
// feedback list for one installed plugin project.
type RevisePluginRequest struct {
	Feedback []string `json:"feedback"`
}

// RevisePlugin sends POST /api/v1/plugingen/projects/{name}/revise and
// returns the decoded data ({project, validation, revision}) and meta
// payloads, or an *APIError on failure. It asks for the asynchronous
// answer and polls the shared generation status endpoint until the job
// ends.
func (c *Client) RevisePlugin(
	ctx context.Context,
	name string,
	req RevisePluginRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.runJob(ctx, fmt.Sprintf("/api/v1/plugingen/projects/%s/revise", name), req, "plugin_revise", func(jobID string) string {
		return "/api/v1/plugingen/generate/status/" + jobID
	}, PluginGenerateTimeout)
}

// PluginProjectsList sends GET /api/v1/plugingen/projects and returns the
// decoded data (installed projects) and meta payloads.
func (c *Client) PluginProjectsList(
	ctx context.Context,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/v1/plugingen/projects", nil, nil)
}

// PluginDownload streams GET /api/v1/plugingen/projects/{name}/download into
// output under the caller's download bounds.
func (c *Client) PluginDownload(
	ctx context.Context,
	name string,
	output io.Writer,
	opts DownloadOptions,
) error {
	return c.downloadIntoBody(ctx, fmt.Sprintf("/api/v1/plugingen/projects/%s/download", name), output, opts)
}

// PluginBuild sends POST /api/v1/plugingen/projects/{name}/build and returns
// the decoded data ({installed, requiresRestart}) and meta payloads, or an
// *APIError on failure. It asks for the asynchronous answer and polls until
// the build ends; an older server that answers 200 directly is returned as
// the final result.
func (c *Client) PluginBuild(
	ctx context.Context,
	name string,
) (json.RawMessage, json.RawMessage, error) {
	return c.runJob(ctx, fmt.Sprintf("/api/v1/plugingen/projects/%s/build", name), nil, "plugin_build", func(jobID string) string {
		return fmt.Sprintf("/api/v1/plugingen/projects/%s/build/status/%s", name, jobID)
	}, PluginGenerateTimeout)
}

// PluginDelete sends DELETE /api/v1/plugingen/projects/{name} and returns the
// decoded data and meta payloads.
func (c *Client) PluginDelete(
	ctx context.Context,
	name string,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/plugingen/projects/%s", name), nil, nil)
}

// PluginsStatus sends GET /api/v1/plugins and returns the decoded data
// (loaded plugins) and meta payloads.
func (c *Client) PluginsStatus(
	ctx context.Context,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, "/api/v1/plugins", nil, nil)
}
