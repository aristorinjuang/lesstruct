package api

import (
	"context"
	"encoding/json"
	"net/http"
	"slices"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel"
	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
	textgendomain "github.com/aristorinjuang/lesstruct/modules/textgen/domain"
)

const (
	maxTextGenPromptLength = 50000

	// formatTiptap and formatHTML mirror the content domain's format vocabulary
	// for request validation. The handler only branches on these two values;
	// content persistence owns the canonical definitions.
	formatTiptap = "tiptap"
	formatHTML   = "html"
)

func normalizeFormat(format string) string {
	normalized := strings.ToLower(strings.TrimSpace(format))
	if normalized == "" {
		return formatTiptap
	}
	return normalized
}

func validateFormat(format string) bool {
	return format == formatTiptap || format == formatHTML
}

// textGenEnhanceRequest is the JSON body for the Enhance endpoint.
type textGenEnhanceRequest struct {
	Content      string `json:"content"`
	Format       string `json:"format"`
	ExistingHTML string `json:"existingHtml"`
}

// textGenTranslateRequest is the JSON body for the Translate endpoint.
type textGenTranslateRequest struct {
	Content         string `json:"content"`
	SourceLang      string `json:"sourceLang"`
	TargetLang      string `json:"targetLang"`
	Format          string `json:"format"`
	Title           string `json:"title"`
	MetaDescription string `json:"metaDescription"`
}

// textGenResponse is the JSON body for text generation responses.
// Title and MetaDescription are populated for tiptap enhancement only;
// HTML generation and translation return Content alone.
type textGenResponse struct {
	Content         string `json:"content"`
	Title           string `json:"title,omitempty"`
	MetaDescription string `json:"metaDescription,omitempty"`
}

// TextGenerationService defines the interface for AI text generation.
type TextGenerationService interface {
	EnhanceText(
		ctx context.Context,
		content, format, mediaContext string,
	) (textgendomain.EnhanceResult, error)
	TranslateText(
		ctx context.Context,
		content, title, metaDescription, sourceLang, targetLang, format string,
	) (textgendomain.TranslateResult, error)
}

// MediaLister provides access to media items for AI context injection.
type MediaLister interface {
	ListByCursor(ctx context.Context, userID int, limit int, beforeID int) ([]*mediadomain.Media, error)
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanPublish(name string) bool
}

// TextGenHandlerOption configures a TextGenHandler. A role service makes the
// publish capability config-driven; without one every authenticated user may
// generate (the legacy behavior).
type TextGenHandlerOption func(*TextGenHandler)

// WithRoleService attaches the config-driven role registry so enhance and
// translate are gated by the caller's CanPublish capability.
func WithRoleService(rs RoleCapabilities) TextGenHandlerOption {
	return func(h *TextGenHandler) {
		h.roleService = rs
	}
}

// discardLogger drops log lines. It backs the nil-logger fallback in
// NewTextGenHandler so the handler is safe to construct in any context.
type discardLogger struct{}

func (discardLogger) Info(string, ...any) {}

func (discardLogger) Error(string, ...any) {}

// TextGenHandler handles AI text generation requests.
type TextGenHandler struct {
	textGenService TextGenerationService
	mediaService   MediaLister
	logger         kernel.Logger
	roleService    RoleCapabilities
}

// publishAllowed reports whether the caller's role may generate text. Without
// a role service every authenticated user may, matching the legacy behavior.
func (h *TextGenHandler) publishAllowed(r *http.Request) bool {
	if h.roleService == nil {
		return true
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return false
	}
	return slices.ContainsFunc(principal.Roles, func(role string) bool {
		return h.roleService.CanPublish(role)
	})
}

// Enhance handles the "Enhance with AI" / "Generate with AI" endpoint.
func (h *TextGenHandler) Enhance(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}

	var req textGenEnhanceRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.logger.Error("Failed to decode enhance request body: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	format := normalizeFormat(req.Format)
	if !validateFormat(format) {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_format", "Invalid format: must be 'tiptap' or 'html'", nil)
		return
	}

	content := strings.TrimSpace(req.Content)
	if content == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content is required", nil)
		return
	}

	existingHTML := strings.TrimSpace(req.ExistingHTML)
	combinedLength := utf8.RuneCountInString(content) + utf8.RuneCountInString(existingHTML)
	if combinedLength > maxTextGenPromptLength {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content is too long", nil)
		return
	}

	// For tiptap format, validate that the content is valid JSON
	if format == formatTiptap {
		var parsed any
		if err := json.Unmarshal([]byte(content), &parsed); err != nil {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content must be valid JSON", nil)
			return
		}
	}

	// Build user prompt: for HTML refinement, combine the instruction with existing HTML
	userPrompt := content
	if format == formatHTML && existingHTML != "" {
		userPrompt = "User instruction:\n" + content +
			"\n\nExisting HTML to refine (treat it as authoritative structure — modify it according to the instruction, keep what already works, reuse its existing CSS custom properties and class names, and output the COMPLETE updated fragment):\n" + existingHTML
	}

	// Build media context for HTML generation
	var mediaContext string
	if format == formatHTML && h.mediaService != nil {
		mediaContext = buildMediaContext(r.Context(), h.mediaService, principal.ID, content)
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()

	enhanced, err := h.textGenService.EnhanceText(ctx, userPrompt, format, mediaContext)
	if err != nil {
		h.logger.Error("Failed to enhance text: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to enhance content", nil)
		return
	}

	sendSuccessResponse(w, http.StatusOK, &textGenResponse{
		Content:         enhanced.Content,
		Title:           enhanced.Title,
		MetaDescription: enhanced.MetaDescription,
	})
}

// Translate handles the "Translate with AI" endpoint.
func (h *TextGenHandler) Translate(w http.ResponseWriter, r *http.Request) {
	if _, ok := kernel.PrincipalFromContext(r.Context()); !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}
	if !h.publishAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "INSUFFICIENT_PERMISSIONS", "You do not have permission to access this resource", nil)
		return
	}

	var req textGenTranslateRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		h.logger.Error("Failed to decode translate request body: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return
	}

	format := normalizeFormat(req.Format)
	if !validateFormat(format) {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_format", "Invalid format: must be 'tiptap' or 'html'", nil)
		return
	}

	content := strings.TrimSpace(req.Content)
	if content == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content is required", nil)
		return
	}
	title := strings.TrimSpace(req.Title)
	metaDescription := strings.TrimSpace(req.MetaDescription)
	combinedLength := utf8.RuneCountInString(content) +
		utf8.RuneCountInString(title) +
		utf8.RuneCountInString(metaDescription)
	if combinedLength > maxTextGenPromptLength {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content is too long", nil)
		return
	}

	sourceLang := strings.TrimSpace(req.SourceLang)
	if sourceLang == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_source_lang", "Source language is required", nil)
		return
	}

	targetLang := strings.TrimSpace(req.TargetLang)
	if targetLang == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_target_lang", "Target language is required", nil)
		return
	}

	// For tiptap format, validate that the content is valid JSON
	if format == formatTiptap {
		var parsed any
		if err := json.Unmarshal([]byte(content), &parsed); err != nil {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_content", "Content must be valid JSON", nil)
			return
		}
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()

	translated, err := h.textGenService.TranslateText(ctx, content, title, metaDescription, sourceLang, targetLang, format)
	if err != nil {
		h.logger.Error("Failed to translate text: %v", err)
		sendErrorResponse(w, http.StatusInternalServerError, "generation_failed", "Failed to translate content", nil)
		return
	}

	sendSuccessResponse(w, http.StatusOK, &textGenResponse{
		Content:         translated.Content,
		Title:           translated.Title,
		MetaDescription: translated.MetaDescription,
	})
}

// NewTextGenHandler creates a new TextGenHandler. A nil logger degrades to a
// discard sink so the handler is safe to construct in any context.
func NewTextGenHandler(
	textGenService TextGenerationService,
	mediaService MediaLister,
	logger kernel.Logger,
	opts ...TextGenHandlerOption,
) *TextGenHandler {
	if logger == nil {
		logger = discardLogger{}
	}
	h := &TextGenHandler{
		textGenService: textGenService,
		mediaService:   mediaService,
		logger:         logger,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}
