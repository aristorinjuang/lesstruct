package api

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strings"

	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
)

type createConversationRequest struct {
	Title string `json:"title"`
}

type updateConversationRequest struct {
	Title  *string `json:"title"`
	Status *string `json:"status"`
}

type sendMessageRequest struct {
	Text            string          `json:"text"`
	Context         json.RawMessage `json:"context"`
	PageContext     string          `json:"pageContext"`
	ClientMessageID string          `json:"clientMessageId"`
}

func (req sendMessageRequest) pageContext() string {
	if req.PageContext != "" {
		return req.PageContext
	}
	if len(req.Context) == 0 {
		return ""
	}
	var text string
	if err := json.Unmarshal(req.Context, &text); err == nil {
		return text
	}
	return strings.TrimSpace(string(req.Context))
}

type followUpRequest struct {
	Action string `json:"action"`
}

type sendMessageResponse struct {
	Message      *assistantdomain.Message  `json:"message"`
	OwnerMessage *assistantdomain.Message  `json:"ownerMessage"`
	Proposal     *assistantdomain.Proposal `json:"proposal,omitempty"`
	JobID        string                    `json:"jobId,omitempty"`
}

type confirmResponse struct {
	Proposal *assistantdomain.Proposal `json:"proposal"`
	JobID    string                    `json:"jobId,omitempty"`
}

type briefResponse struct {
	Exists bool                      `json:"exists"`
	Brief  assistantdomain.SiteBrief `json:"brief"`
}

func decodeBody(w http.ResponseWriter, r *http.Request, out any) bool {
	decoder := json.NewDecoder(r.Body)
	if err := decoder.Decode(out); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return false
	}
	return true
}

func decodeStrictBody(w http.ResponseWriter, r *http.Request, out any) bool {
	raw, err := io.ReadAll(r.Body)
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return false
	}
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if err := decoder.Decode(out); err != nil {
		httpx.Error(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return false
	}
	return true
}
