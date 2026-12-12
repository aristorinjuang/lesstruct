package client

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
)

// ImageGenerateTimeout bounds one AI image generation end to end. The
// server allows two minutes for the provider call, so the client waits a
// little longer instead of sharing the default 30s timeout.
const ImageGenerateTimeout = 130 * time.Second

// GenerateMediaReference is one freshly supplied reference image for a
// GenerateMedia request. Data holds the raw image bytes; Filename only
// labels the multipart part.
type GenerateMediaReference struct {
	Filename string
	Data     []byte
}

// GenerateMediaRequest is the agent media-generate payload. It mirrors the
// server contract documented in docs/api-reference.md — the client
// hard-codes it (it cannot import the server's DTO types). At most one
// sizing mode applies: OG (exact 1200x630), AspectRatio (e.g. "16:9"), or
// Width+Height (exact custom pixels). ReferenceMediaIDs names existing
// library media reused as references; References carries new uploads.
type GenerateMediaRequest struct {
	Prompt            string                   `json:"prompt"`
	OG                bool                     `json:"og,omitempty"`
	AspectRatio       string                   `json:"aspectRatio,omitempty"`
	Width             int                      `json:"width,omitempty"`
	Height            int                      `json:"height,omitempty"`
	ReferenceMediaIDs []int                    `json:"referenceMediaIds,omitempty"`
	References        []GenerateMediaReference `json:"-"`
}

// GenerateMedia sends POST /api/v1/media/generate and returns the decoded
// data (the new media projection) and meta payloads, or an *APIError on
// failure. Prompt-only requests go out as JSON; requests with reference
// uploads go out as multipart/form-data. Generation can take up to two
// minutes server-side, so the call uses a dedicated client with
// ImageGenerateTimeout instead of the shared 30s client.
func (c *Client) GenerateMedia(
	ctx context.Context,
	req GenerateMediaRequest,
) (json.RawMessage, json.RawMessage, error) {
	if strings.TrimSpace(req.Prompt) == "" {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "prompt is required",
		}
	}
	if len(req.References)+len(req.ReferenceMediaIDs) > 3 {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "VALIDATION_ERROR",
			Message:    "at most 3 reference images are allowed",
		}
	}
	for _, reference := range req.References {
		if len(reference.Data) > 10<<20 {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "VALIDATION_ERROR",
				Message:    "reference image exceeds the 10MB limit",
			}
		}
	}

	generateClient := &http.Client{
		Transport:     c.http.Transport,
		CheckRedirect: redirectPolicy,
		Timeout:       ImageGenerateTimeout,
	}

	if len(req.References) == 0 {
		encoded, err := json.Marshal(req)
		if err != nil {
			return nil, nil, fmt.Errorf("marshal request body: %w", err)
		}
		return c.doRequestWithClient(generateClient, ctx, http.MethodPost, "/api/v1/media/generate", nil, "application/json", bytes.NewReader(encoded))
	}

	var body bytes.Buffer
	writer := multipart.NewWriter(&body)
	writeField := func(name, value string) error {
		if err := writer.WriteField(name, value); err != nil {
			return &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("write %s field: %s", name, err),
			}
		}
		return nil
	}
	if err := writeField("prompt", req.Prompt); err != nil {
		return nil, nil, err
	}
	if req.OG {
		if err := writeField("og", "true"); err != nil {
			return nil, nil, err
		}
	}
	if req.AspectRatio != "" {
		if err := writeField("aspectRatio", req.AspectRatio); err != nil {
			return nil, nil, err
		}
	}
	if req.Width != 0 {
		if err := writeField("width", strconv.Itoa(req.Width)); err != nil {
			return nil, nil, err
		}
	}
	if req.Height != 0 {
		if err := writeField("height", strconv.Itoa(req.Height)); err != nil {
			return nil, nil, err
		}
	}
	if len(req.ReferenceMediaIDs) > 0 {
		parts := make([]string, 0, len(req.ReferenceMediaIDs))
		for _, id := range req.ReferenceMediaIDs {
			parts = append(parts, strconv.Itoa(id))
		}
		if err := writeField("referenceMediaIds", strings.Join(parts, ",")); err != nil {
			return nil, nil, err
		}
	}
	for _, reference := range req.References {
		part, err := writer.CreateFormFile("references", reference.Filename)
		if err != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("create reference part: %s", err),
			}
		}
		if _, err := part.Write(reference.Data); err != nil {
			return nil, nil, &APIError{
				StatusCode: 0,
				Code:       "MULTIPART_ERROR",
				Message:    fmt.Sprintf("write reference bytes: %s", err),
			}
		}
	}
	if err := writer.Close(); err != nil {
		return nil, nil, &APIError{
			StatusCode: 0,
			Code:       "MULTIPART_ERROR",
			Message:    fmt.Sprintf("close multipart writer: %s", err),
		}
	}

	return c.doRequestWithClient(generateClient, ctx, http.MethodPost, "/api/v1/media/generate", nil, writer.FormDataContentType(), &body)
}
