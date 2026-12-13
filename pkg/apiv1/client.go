package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// ReencodeTimeout bounds one media re-encode run end to end. The run
// rewrites the whole library server-side and takes minutes on real
// libraries, so it cannot share the default 30s client timeout. Fifteen
// minutes covers large libraries while still failing loudly against a hung
// server or a dropped connection; the caller controls earlier cancellation
// via ctx.
const ReencodeTimeout = 15 * time.Minute

// envelope mirrors the server's {data, error, meta} JSON envelope. data and meta
// are kept as RawMessage so callers decode the payload themselves; the client
// never imports the server's response types (the HTTP API is the hard boundary).
type envelope struct {
	Data  json.RawMessage `json:"data,omitempty"`
	Error *errorInfo      `json:"error,omitempty"`
	Meta  json.RawMessage `json:"meta,omitempty"`
}

// errorInfo is the structured error object the server returns under envelope.error.
type errorInfo struct {
	Code    string          `json:"code"`
	Message string          `json:"message"`
	Details json.RawMessage `json:"details,omitempty"`
}

// codeForStatus maps a bare HTTP status to a best-effort UPPER_SNAKE code when
// the server returned no error object.
func codeForStatus(status int) string {
	switch {
	case status == http.StatusUnauthorized:
		return "UNAUTHORIZED"
	case status == http.StatusNotFound:
		return "NOT_FOUND"
	case status == http.StatusTooManyRequests:
		return "RATE_LIMITED"
	case status >= 500:
		return "INTERNAL_ERROR"
	case status >= 400:
		return "VALIDATION_ERROR"
	default:
		return ""
	}
}

// redirectPolicy is the client's CheckRedirect policy: it forwards the
// Authorization header only when the redirect target has the exact same
// origin — scheme *and* host (including port) — as the original request.
// Anything else (cross-host, cross-port, scheme change in either direction)
// drops the header, so an admin-equivalent API key is never forwarded to a
// destination the operator did not address the original request to: not a
// same-host sidecar, not a http downgrade carrying it in cleartext, and
// not even an http→https upgrade (the destination would 401 loudly instead
// of silently receiving the key on a different origin). Comparison is on
// req.URL (the redirect target) against via[0].URL (the original request),
// not the intermediate hops.
func redirectPolicy(req *http.Request, via []*http.Request) error {
	if len(via) > 0 && (req.URL.Scheme != via[0].URL.Scheme || req.URL.Host != via[0].URL.Host) {
		req.Header.Del("Authorization")
	}
	return nil
}

// APIError is returned by Client methods when the request fails or the server
// returns an error envelope. StatusCode carries the HTTP status (0 for a
// transport-level failure); Code/Message come from the server's error object.
// Details carries the raw error.details payload when the server sent one
// (e.g. the theme generator's validation findings on a failed gate) so
// callers can surface the reason, not just the code.
type APIError struct {
	StatusCode int
	Code       string
	Message    string
	Details    json.RawMessage
}

// Error implements the error interface.
func (e *APIError) Error() string {
	if e.Code != "" {
		return fmt.Sprintf("%s: %s", e.Code, e.Message)
	}
	return e.Message
}

// Usage returns the token usage carried in the error details, and whether
// the details carried usage at all. A failed generation still reports the
// tokens its model calls spent.
func (e *APIError) Usage() (TokenUsage, bool) {
	if e == nil {
		return TokenUsage{}, false
	}
	return DataUsage(e.Details)
}

// CreateContentRequest is the agent content-create payload. It mirrors the
// {data, error, meta} contract documented in docs/api-reference.md — the client
// hard-codes it (it cannot import the server's DTO types).
//
// All metadata fields (PostType, Tags, Language) use `omitempty` so an unset
// value is identical on the wire to a default-zero request. Tags must already
// be normalized by the caller (the CLI's normalizeTags helper trims, drops
// empties, and dedupes); the server re-validates via contentdomain.ValidateTags.
// Language is forwarded as-given — the server is the single source of truth
// for the configured-languages list (it returns ErrInvalidLanguage for an
// unknown code, mapped to 400 VALIDATION_ERROR by the CLI's exit code map).
type CreateContentRequest struct {
	Title              string         `json:"title"`
	Slug               string         `json:"slug,omitempty"`
	Body               string         `json:"body"`
	Format             string         `json:"format,omitempty"`
	PostType           string         `json:"postType,omitempty"`
	Tags               []string       `json:"tags,omitempty"`
	Language           string         `json:"language,omitempty"`
	IsPublished        bool           `json:"isPublished,omitempty"`
	CustomFields       map[string]any `json:"customFields,omitempty"`
	TranslationGroupID *int           `json:"translationGroupId,omitempty"`
}

// UpdateContentRequest is the agent content-update payload. It carries the same
// fields as CreateContentRequest because the server's PUT /api/v1/content/{id}
// accepts the same ContentRequest shape. The server preserves the
// server-managed fields (SEO metadata — metaDescription / ogTitle / ogDescription,
// allowComments, translationGroupId) from the existing item; the client does
// not surface a flag for translationGroupId on update (the server ignores it).
// CustomFields may be set: when non-nil it replaces the item's custom fields
// (preserving plugin-managed system fields); when nil the existing custom
// fields are preserved. The client cannot import the server's DTO types so the
// subset is re-declared here.
type UpdateContentRequest struct {
	Title        string         `json:"title"`
	Body         string         `json:"body"`
	Format       string         `json:"format,omitempty"`
	PostType     string         `json:"postType,omitempty"`
	Tags         []string       `json:"tags,omitempty"`
	Language     string         `json:"language,omitempty"`
	IsPublished  bool           `json:"isPublished,omitempty"`
	CustomFields map[string]any `json:"customFields,omitempty"`
}

// ListContentFilters is the cmd-layer projection of contentdomain.ContentFilters
// for the agent List endpoint. The CLI re-declares the shape (it cannot import
// server-internal types) so the wire contract is the source of truth, and only
// the fields used by the agent v1 surface are exposed here. Tags is intentionally
// a slice — the wire format uses repeated ?tag= keys (one per tag, AND-of-tags
// on the server). An empty / zero struct produces a no-filter call (server returns
// the unfiltered list).
type ListContentFilters struct {
	Tags     []string
	Language string
	Status   string
	PostType string
	Author   string
	Search   string
}

// UploadMediaRequest is the multipart payload sent to POST /api/v1/media. It
// is built in memory by UploadMedia — callers supply the file reader + filename
// and an optional metadata map (the server reads `altText` today; the map
// values are passed through as typed JSON so non-string values such as numbers
// or booleans are accepted, even though the server currently persists only
// `altText`). The client validates that File is non-nil and Filename is
// non-empty so a bad call site fails fast with a clear error instead of a
// runtime panic.
type UploadMediaRequest struct {
	File     io.Reader
	Filename string
	Metadata map[string]any
}

// CreateCommentRequest is the agent comment-create payload. It mirrors the
// {data, error, meta} contract documented in docs/api-reference.md — the client
// hard-codes it (it cannot import the server's DTO types).
type CreateCommentRequest struct {
	Comment string `json:"comment"`
}

// ImportWordPressRequest is the multipart payload sent to POST
// /api/v1/wordpress/import. It carries the WXR XML file and optional
// skipMedia flag.
type ImportWordPressRequest struct {
	// File is the WXR XML file reader.
	File io.Reader
	// Filename is the file name used in the multipart form.
	Filename string
	// SkipMedia, when true, tells the server to skip downloading
	// inline images and featured images during import.
	SkipMedia bool
}

// ImportHugoRequest is the multipart payload sent to POST
// /api/v1/hugo/import. It carries a tar.gz archive of the Hugo project
// (containing at least a content/ directory) and an optional skipMedia flag.
type ImportHugoRequest struct {
	// File is the tar.gz archive reader.
	File io.Reader
	// Filename is the archive file name used in the multipart form.
	Filename string
	// SkipMedia, when true, tells the server to skip migrating static
	// images into Lesstruct media; images stay linked to their original
	// paths or URLs.
	SkipMedia bool
}

// ImportJobStatus reflects the current state of an in-flight or completed
// WordPress import job, mirroring the server's importJob JSON shape.
type ImportJobStatus struct {
	State         string   `json:"state"`
	Imported      int      `json:"imported"`
	Skipped       int      `json:"skipped"`
	UsersImported int      `json:"usersImported"`
	Total         int      `json:"total"`
	Errors        []string `json:"errors,omitempty"`
	StartedAt     string   `json:"startedAt"`
	FinishedAt    string   `json:"finishedAt,omitempty"`
}

// DownloadOptions bounds a tarball download. Timeout caps the whole
// request (dial through body); MaxBytes caps the body size — a limit the
// operator can raise with --max-download-size for genuinely huge sites.
// Zero values mean unbounded (the historical behavior); prefer explicit
// bounds against untrusted servers.
type DownloadOptions struct {
	Timeout  time.Duration
	MaxBytes int64
}

// Client is a typed HTTP client over the /api/v1 surface. It depends only on
// the JSON contract (stdlib) — it imports no server internals — which is what
// lets the lesstruct-cli and lesstruct-mcp binaries share it. Construct it with New.
type Client struct {
	baseURL *url.URL
	apiKey  string
	http    *http.Client
}

// do sends a JSON request and decodes the {data, error, meta} envelope. On any
// failure (transport error, non-2xx, or an error envelope) it returns an
// *APIError so the caller can map it to an exit code; on success it returns the
// raw data and meta payloads for the caller to decode.
//
// An empty query is nil; otherwise it is appended to the path. A 204 No Content,
// a 304 Not Modified, or any 2xx with an empty body returns (nil, nil, nil) so
// the caller can treat it as a success-without-data (used by DeleteContent).
//
// For non-JSON bodies (e.g. multipart/form-data media uploads), use doRaw.
func (c *Client) do(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	body any,
) (json.RawMessage, json.RawMessage, error) {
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
	return c.doRequest(ctx, method, path, query, contentType, reader)
}

// doRaw is the non-JSON sibling of do. It sends an arbitrary body with an
// explicit Content-Type (e.g. "multipart/form-data; boundary=…") and decodes
// the {data, error, meta} envelope the same way. Used by UploadMedia for the
// multipart upload. The 204/304/empty-2xx + 200+envelope defenses from
// doRequest apply unchanged.
func (c *Client) doRaw(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	contentType string,
	body io.Reader,
) (json.RawMessage, json.RawMessage, error) {
	return c.doRequest(ctx, method, path, query, contentType, body)
}

// doRequest is the shared core of do (JSON) and doRaw (arbitrary body). It
// builds the URL, builds the request, sends it via the client's HTTP client,
// and decodes the {data, error, meta} envelope — including the 204/304/empty-2xx
// + 200+envelope defenses (which are applied uniformly to every code path).
func (c *Client) doRequest(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	contentType string,
	body io.Reader,
) (json.RawMessage, json.RawMessage, error) {
	return c.doRequestWithClient(c.http, ctx, method, path, query, contentType, body)
}

// doRequestWithClient is like doRequest but uses the supplied http.Client
// instead of c.http, so callers can supply a custom client (e.g. with a
// different timeout) without mutating the shared c.http field.
func (c *Client) doRequestWithClient(
	httpClient *http.Client,
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	contentType string,
	body io.Reader,
) (json.RawMessage, json.RawMessage, error) {
	data, meta, _, err := c.doRequestFull(httpClient, ctx, method, path, query, contentType, body, nil)
	return data, meta, err
}

// doRequestFull additionally reports the HTTP status and accepts extra
// request headers. Generation calls use it to tell a 202 job answer from
// the final 200 and to send Prefer: respond-async.
func (c *Client) doRequestFull(
	httpClient *http.Client,
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	contentType string,
	body io.Reader,
	headers map[string]string,
) (json.RawMessage, json.RawMessage, int, error) {
	reqURL := c.baseURL.JoinPath(path)
	if len(query) > 0 {
		reqURL.RawQuery = query.Encode()
	}
	req, err := http.NewRequestWithContext(ctx, method, reqURL.String(), body)
	if err != nil {
		return nil, nil, 0, &APIError{StatusCode: 0, Code: "REQUEST_ERROR", Message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)
	req.Header.Set("Accept", "application/json")
	if contentType != "" {
		req.Header.Set("Content-Type", contentType)
	}
	for name, value := range headers {
		req.Header.Set(name, value)
	}

	resp, err := httpClient.Do(req)
	if err != nil {
		return nil, nil, 0, &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()

	raw, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, nil, resp.StatusCode, &APIError{StatusCode: resp.StatusCode, Message: fmt.Sprintf("read response: %s", err)}
	}

	// 204 No Content, 304 Not Modified, or any 2xx with an empty body — success
	// with no envelope. The server's DELETE /api/v1/content/{id} returns 204;
	// 304/empty-2xx are the conventional "no body" responses. Anything 4xx/5xx
	// with an empty body is still an error (the empty body just means the
	// server didn't include an error envelope — the 4xx/5xx is the signal).
	//
	// Belt-and-suspenders: RFC 7230/7232 say 204/304 must NOT have a body. A
	// misbehaving server returning one with an error envelope is a server
	// contract violation; surface it instead of silently reporting success.
	if resp.StatusCode == http.StatusNoContent ||
		resp.StatusCode == http.StatusNotModified ||
		(resp.StatusCode < 300 && len(raw) == 0) {
		if len(raw) > 0 {
			var probe envelope
			if err := json.Unmarshal(raw, &probe); err == nil && probe.Error != nil {
				return nil, nil, resp.StatusCode, &APIError{
					StatusCode: resp.StatusCode,
					Code:       probe.Error.Code,
					Message:    probe.Error.Message,
				}
			}
		}
		return nil, nil, resp.StatusCode, nil
	}

	var env envelope
	if err := json.Unmarshal(raw, &env); err != nil {
		return nil, nil, resp.StatusCode, &APIError{
			StatusCode: resp.StatusCode,
			Message:    fmt.Sprintf("unexpected non-JSON response (status %d)", resp.StatusCode),
		}
	}

	if env.Error != nil {
		return nil, nil, resp.StatusCode, &APIError{
			StatusCode: resp.StatusCode,
			Code:       env.Error.Code,
			Message:    env.Error.Message,
			Details:    env.Error.Details,
		}
	}
	if resp.StatusCode >= 400 {
		return nil, nil, resp.StatusCode, &APIError{
			StatusCode: resp.StatusCode,
			Code:       codeForStatus(resp.StatusCode),
			Message:    fmt.Sprintf("request failed (status %d)", resp.StatusCode),
		}
	}

	return env.Data, env.Meta, resp.StatusCode, nil
}

// Do sends an arbitrary JSON request with the given method to path and returns
// the decoded data and meta payloads, or an *APIError on failure. It is the
// escape hatch behind the lesstruct-mcp generic api tool and ad-hoc callers:
// prefer the typed methods (CreateContent, OrdersList, ...) when one exists,
// since they encode the endpoint's contract. The path must be an /api/v1/... route;
// the body, when non-nil, is marshaled as JSON.
func (c *Client) Do(
	ctx context.Context,
	method string,
	path string,
	query url.Values,
	body any,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, method, path, query, body)
}

// CreateContent POSTs a content-create request to /api/v1/content and returns
// the decoded data and meta payloads, or an *APIError on failure.
func (c *Client) CreateContent(
	ctx context.Context,
	req CreateContentRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, "/api/v1/content", nil, req)
}

// GetContent sends GET /api/v1/content/{id} and returns the decoded data and
// meta payloads, or an *APIError on failure.
func (c *Client) GetContent(
	ctx context.Context,
	id int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/content/%d", id), nil, nil)
}

// ListContent sends GET /api/v1/content?limit=&cursor=&tag=&language=&status=&post_type=&author=&search=
// and returns the decoded data (a bare array of content projections) and meta
// (with pagination), or an *APIError on failure. A limit of 0 (or negative) is
// passed as "no limit" (the server uses its default); an empty cursor is passed
// as "no cursor" (the first page). Each non-empty filter field emits its query
// key; an empty field is omitted entirely so the wire stays minimal. Tags is
// expanded into repeated ?tag= keys (one per tag) so the server can AND-of-tags.
func (c *Client) ListContent(
	ctx context.Context,
	limit int,
	cursor string,
	filters ListContentFilters,
) (json.RawMessage, json.RawMessage, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	// url.Values supports repeated keys via the slice form; Encode produces
	// `tag=foo&tag=bar` for a 2-element slice — the agent handler reads the
	// whole slice via r.URL.Query()["tag"].
	if len(filters.Tags) > 0 {
		query["tag"] = filters.Tags
	}
	if filters.Language != "" {
		query.Set("language", filters.Language)
	}
	if filters.Status != "" {
		query.Set("status", filters.Status)
	}
	if filters.PostType != "" {
		query.Set("post_type", filters.PostType)
	}
	if filters.Author != "" {
		query.Set("author", filters.Author)
	}
	if filters.Search != "" {
		query.Set("search", filters.Search)
	}
	return c.do(ctx, http.MethodGet, "/api/v1/content", query, nil)
}

// DeleteContent sends DELETE /api/v1/content/{id}. A 204 No Content success
// returns (nil, nil, nil); a 404 or other 4xx/5xx returns an *APIError.
func (c *Client) DeleteContent(
	ctx context.Context,
	id int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/content/%d", id), nil, nil)
}

// PublishContent sends POST /api/v1/content/{id}/publish with an empty body
// and returns the decoded data and meta payloads, or an *APIError on failure.
// The server endpoint is idempotent: publishing an already-published post
// returns 200 with the current projection. Ownership is enforced server-side;
// a non-admin non-owner call returns 404 (not 403, no disclosure).
func (c *Client) PublishContent(
	ctx context.Context,
	id int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v1/content/%d/publish", id), nil, nil)
}

// UnpublishContent sends POST /api/v1/content/{id}/unpublish with an empty
// body and returns the decoded data and meta payloads, or an *APIError on
// failure. The server endpoint is idempotent: unpublishing an already-draft
// post returns 200 with the current projection. Same ownership contract as
// PublishContent.
func (c *Client) UnpublishContent(
	ctx context.Context,
	id int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v1/content/%d/unpublish", id), nil, nil)
}

// UpdateContent sends PUT /api/v1/content/{id} with the given request body and
// returns the decoded data and meta payloads, or an *APIError on failure. The
// request body is the same shape as CreateContent. The server's update handler
// preserves the server-managed fields (SEO metadata — metaDescription / ogTitle
// / ogDescription, allowComments, translationGroupId) from the existing item,
// so a partial update that omits them is safe; postType / tags / language are
// now settable and forwarded as-given (the server validates them).
func (c *Client) UpdateContent(
	ctx context.Context,
	id int,
	req UpdateContentRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v1/content/%d", id), nil, req)
}

// SetSystemFields sends PUT /api/v1/content/{id}/system-fields with the given
// system field key/value pairs and returns the decoded data and meta payloads, or
// an *APIError on failure. System fields are admin-managed metadata (e.g.
// editorial_status, internal_notes), so the server returns 403 FORBIDDEN unless
// the API key belongs to an Admin; an unknown key returns ErrUnknownSystemFieldKey
// and a value that fails the field schema returns ErrSystemFieldValidation, both
// surfaced as a 400 VALIDATION_ERROR.
func (c *Client) SetSystemFields(
	ctx context.Context,
	id int,
	systemFields map[string]any,
) (json.RawMessage, json.RawMessage, error) {
	body := struct {
		SystemFields map[string]any `json:"systemFields"`
	}{SystemFields: systemFields}
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v1/content/%d/system-fields", id), nil, body)
}

// UploadMedia sends POST /api/v1/media as multipart/form-data with a `file`
// part and an optional `metadata` JSON part, then returns the decoded data
// and meta payloads (the server returns 200 with the media projection in the
// data envelope) or an *APIError on failure.
//
// The multipart body is buffered in memory; the server enforces its own size
// limit at r.ParseMultipartForm. The 204/304+envelope defenses from
// doRequest apply unchanged.
func (c *Client) UploadMedia(
	ctx context.Context,
	req UploadMediaRequest,
) (json.RawMessage, json.RawMessage, error) {
	if req.File == nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "File is required",
		}
	}
	if req.Filename == "" {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "Filename is required",
		}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", req.Filename)
	if err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("create file part: %s", err),
		}
	}
	if _, err = io.Copy(part, req.File); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("copy file bytes: %s", err),
		}
	}

	if len(req.Metadata) > 0 {
		metaJSON, mErr := json.Marshal(req.Metadata)
		if mErr != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("marshal metadata: %s", mErr),
			}
		}
		if err = writer.WriteField("metadata", string(metaJSON)); err != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("write metadata field: %s", err),
			}
		}
	}

	if err = writer.Close(); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("close multipart writer: %s", err),
		}
	}

	return c.doRaw(ctx, http.MethodPost, "/api/v1/media", nil, writer.FormDataContentType(), &body)
}

// GetMedia sends GET /api/v1/media/{id} and returns the decoded data and meta
// payloads, or an *APIError on failure.
func (c *Client) GetMedia(
	ctx context.Context,
	id int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/media/%d", id), nil, nil)
}

// ListMedia sends GET /api/v1/media?limit=&cursor= and returns the decoded
// data (a bare array of media projections) and meta (with pagination), or an
// *APIError on failure. A limit of 0 (or negative) is passed as "no limit"
// (the server uses its default); an empty cursor is passed as "no cursor"
// (the first page).
func (c *Client) ListMedia(
	ctx context.Context,
	limit int,
	cursor string,
) (json.RawMessage, json.RawMessage, error) {
	query := url.Values{}
	if limit > 0 {
		query.Set("limit", strconv.Itoa(limit))
	}
	if cursor != "" {
		query.Set("cursor", cursor)
	}
	return c.do(ctx, http.MethodGet, "/api/v1/media", query, nil)
}

// ReencodeMedia sends POST /api/v1/media/reencode with an empty body and
// returns the decoded data ({processed, skipped, bytesBefore, bytesAfter})
// and meta payloads, or an *APIError on failure. Admin only: the server
// returns 403 FORBIDDEN to a non-admin key.
//
// The run takes minutes server-side, so this call uses a dedicated client
// with ReencodeTimeout instead of the shared 30s client.
func (c *Client) ReencodeMedia(
	ctx context.Context,
) (json.RawMessage, json.RawMessage, error) {
	reencodeClient := &http.Client{
		Transport:     c.http.Transport,
		CheckRedirect: redirectPolicy,
		Timeout:       ReencodeTimeout,
	}
	return c.doRequestWithClient(reencodeClient, ctx, http.MethodPost, "/api/v1/media/reencode", nil, "", nil)
}

// CreateComment POSTs a comment to /api/v1/content/{id}/comments and returns the
// decoded data and meta payloads, or an *APIError on failure.
func (c *Client) CreateComment(
	ctx context.Context,
	contentID int,
	req CreateCommentRequest,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodPost, fmt.Sprintf("/api/v1/content/%d/comments", contentID), nil, req)
}

// ListComments sends GET /api/v1/content/{id}/comments and returns the decoded
// data (a bare array of comment projections) and meta, or an *APIError on failure.
func (c *Client) ListComments(
	ctx context.Context,
	contentID int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodGet, fmt.Sprintf("/api/v1/content/%d/comments", contentID), nil, nil)
}

// DeleteComment sends DELETE /api/v1/content/{id}/comments/{commentId}. A 204 No
// Content success returns (nil, nil, nil); a 404 or other 4xx/5xx returns an
// *APIError. An admin key may delete any comment; a non-admin key only its own
// (the server returns 404 for a comment the caller does not own, no disclosure).
func (c *Client) DeleteComment(
	ctx context.Context,
	contentID int,
	commentID int,
) (json.RawMessage, json.RawMessage, error) {
	return c.do(ctx, http.MethodDelete, fmt.Sprintf("/api/v1/content/%d/comments/%d", contentID, commentID), nil, nil)
}

// UpdateCommentStatus sends PUT /api/v1/content/{id}/comments/{commentId}/status
// with the given status (approved/rejected/spam) and returns the decoded data
// and meta payloads, or an *APIError on failure. Admin only: the server returns
// 403 FORBIDDEN to a non-admin key.
func (c *Client) UpdateCommentStatus(
	ctx context.Context,
	contentID int,
	commentID int,
	status string,
) (json.RawMessage, json.RawMessage, error) {
	body := struct {
		Status string `json:"status"`
	}{Status: status}
	return c.do(ctx, http.MethodPut, fmt.Sprintf("/api/v1/content/%d/comments/%d/status", contentID, commentID), nil, body)
}

// downloadIntoBody streams a GET tarball into output with the redirect
// policy, timeout, and size cap applied. A tripped cap or a timeout
// surfaces as an *APIError so the caller can fail loudly instead of
// writing a truncated archive.
func (c *Client) downloadIntoBody(ctx context.Context, path string, output io.Writer, opts DownloadOptions) error {
	if opts.Timeout > 0 {
		var cancel context.CancelFunc
		ctx, cancel = context.WithTimeout(ctx, opts.Timeout)
		defer cancel()
	}

	reqURL := c.baseURL.JoinPath(path)
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, reqURL.String(), nil)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "REQUEST_ERROR", Message: err.Error()}
	}
	req.Header.Set("Authorization", "Bearer "+c.apiKey)

	downloadClient := &http.Client{
		CheckRedirect: redirectPolicy,
		Timeout:       opts.Timeout,
	}

	resp, err := downloadClient.Do(req)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: err.Error()}
	}
	defer func() { _ = resp.Body.Close() }()

	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		msg := strings.TrimSpace(string(body))
		if msg == "" {
			return &APIError{StatusCode: resp.StatusCode, Code: codeForStatus(resp.StatusCode), Message: fmt.Sprintf("request failed (status %d)", resp.StatusCode)}
		}
		return &APIError{StatusCode: resp.StatusCode, Code: codeForStatus(resp.StatusCode), Message: msg}
	}

	body := io.Reader(resp.Body)
	if opts.MaxBytes > 0 {
		// One byte past the cap distinguishes "exactly at the cap" (kept)
		// from "over the cap" (refused).
		body = io.LimitReader(resp.Body, opts.MaxBytes+1)
	}
	n, err := io.Copy(output, body)
	if err != nil {
		return &APIError{StatusCode: 0, Code: "NETWORK_ERROR", Message: fmt.Sprintf("download failed: %s", err)}
	}
	if opts.MaxBytes > 0 && n > opts.MaxBytes {
		return &APIError{StatusCode: 0, Code: "LIMIT_EXCEEDED", Message: fmt.Sprintf("download exceeded the %d byte limit", opts.MaxBytes)}
	}

	return nil
}

// ExportContent streams the export tar.gz from GET /api/v1/export into output.
// output receives the raw tar.gz bytes on success; any error is an *APIError.
// Bounds come from DownloadOptions; the caller controls the overall deadline
// via ctx as well.
func (c *Client) ExportContent(ctx context.Context, output io.Writer, opts DownloadOptions) error {
	return c.downloadIntoBody(ctx, "/api/v1/export", output, opts)
}

// GenerateSite streams the SSG tar.gz from GET /api/v1/ssg into output.
// output receives the raw tar.gz bytes on success; any error is an *APIError.
// Bounds come from DownloadOptions; the caller controls the overall deadline
// via ctx as well.
func (c *Client) GenerateSite(ctx context.Context, output io.Writer, opts DownloadOptions) error {
	return c.downloadIntoBody(ctx, "/api/v1/ssg", output, opts)
}

// ImportWordPress sends POST /api/v1/wordpress/import as multipart/form-data
// with a `file` part and an optional `skipMedia` field, then returns the
// decoded data (containing jobId and state) or an *APIError on failure.
// Uses its own HTTP client without a hard timeout so large uploads succeed;
// the caller controls the overall deadline via ctx.
func (c *Client) ImportWordPress(
	ctx context.Context,
	req ImportWordPressRequest,
) (json.RawMessage, json.RawMessage, error) {
	if req.File == nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "File is required",
		}
	}
	if req.Filename == "" {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "Filename is required",
		}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", req.Filename)
	if err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("create file part: %s", err),
		}
	}
	if _, err = io.Copy(part, req.File); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("copy file bytes: %s", err),
		}
	}

	if req.SkipMedia {
		if err = writer.WriteField("skipMedia", "true"); err != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("write skipMedia field: %s", err),
			}
		}
	}

	if err = writer.Close(); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("close multipart writer: %s", err),
		}
	}

	// Use a separate HTTP client without a hard timeout for the upload
	// (the caller controls the deadline via ctx).
	uploadClient := &http.Client{
		Transport:     c.http.Transport,
		CheckRedirect: redirectPolicy,
	}

	data, meta, apiErr := c.doRequestWithClient(uploadClient, ctx, http.MethodPost, "/api/v1/wordpress/import", nil, writer.FormDataContentType(), &body)
	return data, meta, apiErr
}

// GetImportStatus sends GET /api/v1/wordpress/import/status/{jobId} and
// returns the decoded data (containing the job status) or an *APIError on
// failure. When jobId is empty it fetches the most recent job.
func (c *Client) GetImportStatus(
	ctx context.Context,
	jobID string,
) (json.RawMessage, json.RawMessage, error) {
	path := "/api/v1/wordpress/import/status"
	if jobID != "" {
		path = fmt.Sprintf("/api/v1/wordpress/import/status/%s", jobID)
	}
	return c.do(ctx, http.MethodGet, path, nil, nil)
}

// ImportHugo sends POST /api/v1/hugo/import as multipart/form-data with a
// `file` part (the tar.gz archive) and an optional `skipMedia` field, then
// returns the decoded data (containing jobId and state) or an *APIError on
// failure. Uses its own HTTP client without a hard timeout so large uploads
// succeed; the caller controls the overall deadline via ctx.
func (c *Client) ImportHugo(
	ctx context.Context,
	req ImportHugoRequest,
) (json.RawMessage, json.RawMessage, error) {
	if req.File == nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "File is required",
		}
	}
	if req.Filename == "" {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "Filename is required",
		}
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)

	part, err := writer.CreateFormFile("file", req.Filename)
	if err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("create file part: %s", err),
		}
	}
	if _, err = io.Copy(part, req.File); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("copy file bytes: %s", err),
		}
	}

	if req.SkipMedia {
		if err = writer.WriteField("skipMedia", "true"); err != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("write skipMedia field: %s", err),
			}
		}
	}

	if err = writer.Close(); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("close multipart writer: %s", err),
		}
	}

	// Use a separate HTTP client without a hard timeout for the upload
	// (the caller controls the deadline via ctx).
	uploadClient := &http.Client{
		Transport:     c.http.Transport,
		CheckRedirect: redirectPolicy,
	}

	data, meta, apiErr := c.doRequestWithClient(uploadClient, ctx, http.MethodPost, "/api/v1/hugo/import", nil, writer.FormDataContentType(), &body)
	return data, meta, apiErr
}

// GetHugoImportStatus sends GET /api/v1/hugo/import/status/{jobId} and returns
// the decoded data (containing the job status) or an *APIError on failure. When
// jobId is empty it fetches the most recent job.
func (c *Client) GetHugoImportStatus(
	ctx context.Context,
	jobID string,
) (json.RawMessage, json.RawMessage, error) {
	path := "/api/v1/hugo/import/status"
	if jobID != "" {
		path = fmt.Sprintf("/api/v1/hugo/import/status/%s", jobID)
	}
	return c.do(ctx, http.MethodGet, path, nil, nil)
}

// New builds a Client targeting baseURL authenticated with apiKey. The base URL
// is normalized (trailing slash trimmed) and must be an http(s) scheme + host
// with no userinfo and no path (the client appends /api/v1/...); rejecting a
// path avoids a silent double-prefix when callers proxy under a path. The
// returned Client follows redirects but strips the API key on cross-host hops.
// A default 30s per-request timeout is applied so a hung server cannot block
// the caller indefinitely.
func New(baseURL, apiKey string) (*Client, error) {
	return NewWithClient(baseURL, apiKey, nil)
}

// NewWithClient is New with a caller-supplied HTTP client, so a transport
// front-end can route /api/v1 calls without a network hop (the server's /mcp
// endpoint dispatches them into its own router). A nil httpClient applies the
// same redirect policy and 30s timeout as New; a supplied client is cloned and
// only gains the safe cross-host redirect policy when it has none, so the
// caller keeps its transport, timeout, and jar.
func NewWithClient(baseURL, apiKey string, httpClient *http.Client) (*Client, error) {
	trimmed := strings.TrimRight(baseURL, "/")
	parsed, err := url.Parse(trimmed)
	if err != nil {
		return nil, fmt.Errorf("invalid base url %q: %w", baseURL, err)
	}
	if parsed.Scheme != "http" && parsed.Scheme != "https" {
		return nil, fmt.Errorf("invalid base url %q: scheme must be http or https", baseURL)
	}
	if parsed.Host == "" {
		return nil, fmt.Errorf("invalid base url %q: must include a host", baseURL)
	}
	if parsed.User != nil {
		return nil, fmt.Errorf("invalid base url %q: userinfo is not permitted", baseURL)
	}
	if parsed.Path != "" {
		return nil, fmt.Errorf(
			"invalid base url %q: must be scheme and host only (the client appends /api/v1/...)",
			baseURL,
		)
	}
	if httpClient == nil {
		httpClient = &http.Client{
			CheckRedirect: redirectPolicy,
			Timeout:       30 * time.Second,
		}
	} else {
		cloned := *httpClient
		httpClient = &cloned
		if httpClient.CheckRedirect == nil {
			httpClient.CheckRedirect = redirectPolicy
		}
	}
	return &Client{
		baseURL: parsed,
		apiKey:  apiKey,
		http:    httpClient,
	}, nil
}
