package agent

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
)

const (
	// maxAIPromptLength bounds an AI image generation prompt.
	maxAIPromptLength = 1000
	// maxGenerateMultipartBytes caps AI image generation requests carrying
	// reference images (3 x 10MB references plus form overhead).
	maxGenerateMultipartBytes = 32 << 20
)

// adminRoleName is the reserved administrator role. It matches the users
// module's reserved name; the two reconcile when that module lands.
const adminRoleName = "Admin"

// authenticatedUserID reads the owning user id from the kernel principal the
// Bearer middleware injects. It returns ok=false when no auth middleware ran
// or the id is not a decimal int — a defensive case the handler maps to
// 401 UNAUTHORIZED.
func authenticatedUserID(r *http.Request) (int, bool) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return 0, false
	}
	userID, err := strconv.Atoi(principal.ID)
	if err != nil {
		return 0, false
	}
	return userID, true
}

// authenticatedRole reads the caller's first role from the kernel principal.
// It returns "" when absent (a defensive case — the Bearer middleware always
// sets identity and role together). "" never equals the admin name, so a
// caller that is neither owner nor admin is treated as unauthorized.
func authenticatedRole(r *http.Request) string {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok || len(principal.Roles) == 0 {
		return ""
	}
	return principal.Roles[0]
}

// agentGenerateParams carries a decoded agent GenerateImage request: the
// JSON sizing fields plus any uploaded reference files.
type agentGenerateParams struct {
	GenerateImageRequest
	references []mediadomain.ImageReference
}

// parseAgentReferenceMediaIDs parses comma-separated media IDs from form
// values. It reports success alongside the parsed IDs.
func parseAgentReferenceMediaIDs(values []string) ([]int, bool) {
	var ids []int
	for _, value := range values {
		for part := range strings.SplitSeq(value, ",") {
			part = strings.TrimSpace(part)
			if part == "" {
				continue
			}
			id, err := strconv.Atoi(part)
			if err != nil || id <= 0 {
				return nil, false
			}
			ids = append(ids, id)
		}
	}
	return ids, true
}

// readAgentImageReference reads and validates one reference image upload,
// writing the error response itself on failure.
func readAgentImageReference(
	w http.ResponseWriter,
	header *multipart.FileHeader,
) (mediadomain.ImageReference, bool) {
	file, err := header.Open()
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "failed to read reference image", nil)
		return mediadomain.ImageReference{}, false
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, mediadomain.MaxFileSize+1))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "failed to read reference image", nil)
		return mediadomain.ImageReference{}, false
	}

	reference, err := mediadomain.NewImageReference(data)
	if err != nil {
		if errors.Is(err, mediadomain.ErrFileTooLarge) {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "reference image exceeds 10MB limit. Please use a smaller image", nil)
		} else {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid reference image. Please use an image file (JPG, PNG, WebP)", nil)
		}
		return mediadomain.ImageReference{}, false
	}

	return reference, true
}

// handleMediaError maps a media-domain error to the agent API envelope using UPPER_SNAKE
// codes. It mirrors the content handleError structure but is media-specific: it emits the
// agent error catalog via response.Error (never the legacy lowercase admin codes), and maps
// a *mediadomain.DuplicateMediaError to 409 CONFLICT (the correct REST status for a
// duplicate resource). Auth-path errors (UNAUTHORIZED/INVALID_API_KEY/...) are emitted by
// the middleware, not here.
// Server-side failures (status 500) are logged exactly once here, so a host
// that wires the handler without a log sink still leaves a trace via the
// handler's DefaultLogger fallback. Callers must not log before calling.
func handleMediaError(w http.ResponseWriter, logger kernel.Logger, err error) {
	if _, ok := errors.AsType[*mediadomain.DuplicateMediaError](err); ok {
		httpx.Error(w, http.StatusConflict, "CONFLICT", "media already exists", nil)
		return
	}

	status := http.StatusInternalServerError
	code := "INTERNAL_ERROR"
	message := "An internal error occurred"
	var details any

	switch {
	case errors.Is(err, mediadomain.ErrPrivacyScanFailed):
		code = "PRIVACY_SCAN_FAILED"
		message = "privacy scan failed"
	case errors.Is(err, mediadomain.ErrStorageFailed):
		code = "STORAGE_ERROR"
		message = "Failed to store the uploaded file"
		details = map[string]any{"category": "storage"}
	case errors.Is(err, mediadomain.ErrDatabaseFailed):
		code = "DATABASE_ERROR"
		message = "Failed to save the media record"
		details = map[string]any{"category": "database"}
	case errors.Is(err, mediadomain.ErrProcessingFailed):
		code = "PROCESSING_ERROR"
		message = "Failed to process the uploaded image"
		details = map[string]any{"category": "processing"}
	case errors.Is(err, mediadomain.ErrMediaNotFound):
		status = http.StatusNotFound
		code = "NOT_FOUND"
		message = "Media not found"
	case errors.Is(err, mediadomain.ErrUnauthorized):
		status = http.StatusForbidden
		code = "FORBIDDEN"
		message = "You do not have permission to access this media"
	case errors.Is(err, mediadomain.ErrInvalidFile),
		errors.Is(err, mediadomain.ErrInvalidMimeType),
		errors.Is(err, mediadomain.ErrInvalidFileContent),
		errors.Is(err, mediadomain.ErrFileTooLarge),
		errors.Is(err, mediadomain.ErrInvalidAltText),
		errors.Is(err, mediadomain.ErrInvalidPrompt),
		errors.Is(err, mediadomain.ErrInvalidImageSize),
		errors.Is(err, mediadomain.ErrTooManyImageReferences):
		status = http.StatusBadRequest
		code = "VALIDATION_ERROR"
		message = err.Error()
	case errors.Is(err, mediadomain.ErrImageGenerationNotConfigured):
		status = http.StatusServiceUnavailable
		code = "NOT_CONFIGURED"
		message = "AI image generation is not configured"
	case errors.Is(err, mediadomain.ErrImageReferencesNotSupported):
		status = http.StatusBadRequest
		code = "REFERENCES_NOT_SUPPORTED"
		message = "the configured AI model does not support reference images"
	case errors.Is(err, mediadomain.ErrImageGenerationFailed):
		code = "GENERATION_FAILED"
		message = "failed to generate image"
	}

	if status >= http.StatusInternalServerError {
		logger.Error("media handler error: %v", err)
	}
	httpx.Error(w, status, code, message, details)
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanMedia(name string) bool
}

// MediaService is the narrow slice of the media domain service the agent handlers depend
// on. *mediadomain.Service satisfies it. It is exported so mockery can generate an exported
// constructor callable from the package's *_test files (CLAUDE.md mandates *_test packages,
// which cannot reach an unexported mock).
type MediaService interface {
	Upload(ctx context.Context, req mediadomain.UploadRequest) (*mediadomain.Media, error)
	GetByID(ctx context.Context, id int) (*mediadomain.Media, error)
	ListByCursor(ctx context.Context, userID int, limit int, beforeID int) ([]*mediadomain.Media, error)
	Delete(ctx context.Context, id int, principal kernel.Principal) error
	ReencodeLibrary(ctx context.Context) (mediadomain.ReencodeSummary, error)
	GenerateImage(ctx context.Context, req mediadomain.GenerateImageRequest, principal kernel.Principal) (*mediadomain.Media, error)
	IsImageGenerationEnabled() bool
}

// MediaHandlerOption configures a MediaHandler. A role service makes the upload
// capability config-driven; without one every authenticated user may upload
// (the legacy behavior).
type MediaHandlerOption func(*MediaHandler)

// WithMediaRoleService attaches the config-driven role registry so uploads are gated
// by the caller's CanMedia capability.
func WithMediaRoleService(rs RoleCapabilities) MediaHandlerOption {
	return func(h *MediaHandler) {
		h.roleService = rs
	}
}

// MediaHandler exposes the Bearer-authenticated agent media endpoints. It reuses the
// existing MediaService (which already validates files, hashes, dedups, converts to WebP,
// and builds thumbnail variants) — it never duplicates that logic.
type MediaHandler struct {
	mediaService MediaService
	logger       kernel.Logger
	roleService  RoleCapabilities
}

// uploadAllowed reports whether the caller's role may upload media. Without a
// role service every authenticated user may, matching the legacy behavior.
func (h *MediaHandler) uploadAllowed(r *http.Request) bool {
	if h.roleService == nil {
		return true
	}
	return h.roleService.CanMedia(authenticatedRole(r))
}

// Upload handles POST /api/v1/media. It parses a required `file` part and an optional JSON
// `metadata` part (carrying altText) from multipart/form-data, maps them onto a
// mediadomain.UploadRequest, and delegates to the existing MediaService.Upload. A missing
// `file` part returns 400 VALIDATION_ERROR; the service's own validation (mime/size/alt
// text) and dedup flow through handleMediaError.
func (h *MediaHandler) Upload(w http.ResponseWriter, r *http.Request) {
	userID, ok := authenticatedUserID(r)
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}

	if err := r.ParseMultipartForm(mediadomain.MaxFileSize); err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Failed to parse multipart form", nil)
		return
	}

	if !h.uploadAllowed(r) {
		httpx.Error(w, http.StatusForbidden, "FORBIDDEN", "Your role cannot manage media", nil)
		return
	}

	file, header, err := r.FormFile("file")
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "file part is required", nil)
		return
	}
	defer func() { _ = file.Close() }()

	// The optional JSON `metadata` part carries altText (required by the service for
	// accessibility). An absent/unparseable metadata part leaves altText "" → the service
	// returns ErrInvalidAltText → VALIDATION_ERROR.
	altText := ""
	if meta := r.FormValue("metadata"); meta != "" {
		var md MediaMetadata
		if err := json.Unmarshal([]byte(meta), &md); err == nil {
			altText = md.AltText
		}
	}

	req := mediadomain.UploadRequest{
		File:       file,
		FileHeader: header,
		UserID:     userID,
		AltText:    altText,
	}

	uploaded, err := h.mediaService.Upload(r.Context(), req)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	httpx.Success(w, NewMediaResponse(uploaded))
}

// Get handles GET /api/v1/media/{id}. It returns the media in the envelope, or 404
// NOT_FOUND when it does not exist OR the caller is not allowed to see it (ownership
// scoping: only the owner or an Admin may read a given item — existence is never disclosed,
// consistent with the content visibility model).
func (h *MediaHandler) Get(w http.ResponseWriter, r *http.Request) {
	userID, ok := authenticatedUserID(r)
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}
	role := authenticatedRole(r)

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid media ID", nil)
		return
	}

	mediaItem, err := h.mediaService.GetByID(r.Context(), id)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	if mediaItem.UserID != userID && role != adminRoleName {
		httpx.Error(w, http.StatusNotFound, "NOT_FOUND", "Media not found", nil)
		return
	}

	httpx.Success(w, NewMediaResponse(mediaItem))
}

// List handles GET /api/v1/media. It returns the caller's own media in newest-first order
// using opaque keyset (cursor) pagination — the SAME contract as the content list. It
// reuses the agent package's cursor helpers and the response package's SuccessList/
// Pagination/ListMeta types (introduced for this reuse in Story 2.2).
func (h *MediaHandler) List(w http.ResponseWriter, r *http.Request) {
	userID, ok := authenticatedUserID(r)
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}

	limit := httpx.ParseListLimit(r)
	beforeID, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor", nil)
		return
	}

	items, err := h.mediaService.ListByCursor(r.Context(), userID, limit+1, beforeID)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	hasMore := len(items) > limit
	if hasMore {
		items = items[:limit]
	}
	nextCursor := ""
	if hasMore && len(items) > 0 {
		nextCursor = httpx.EncodeCursor(items[len(items)-1].ID)
	}

	projections := make([]MediaProjection, 0, len(items))
	for _, m := range items {
		projections = append(projections, NewMediaResponse(m).Media)
	}

	httpx.SuccessList(
		w,
		projections,
		httpx.ListMeta{Pagination: httpx.Pagination{NextCursor: nextCursor, HasMore: hasMore}},
	)
}

// Delete handles DELETE /api/v1/media/{id}. It mirrors the browser admin's
// delete: the caller's role must manage media, then the domain deletes
// (owner-or-admin — a non-owner gets 403, a ghost id 404). Success answers
// 204 with no body.
func (h *MediaHandler) Delete(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}
	if !h.uploadAllowed(r) {
		httpx.Error(w, http.StatusForbidden, "FORBIDDEN", "Your role cannot manage media", nil)
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil || id <= 0 {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid media ID", nil)
		return
	}

	if err := h.mediaService.Delete(r.Context(), id, principal); err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

// Reencode handles POST /api/v1/media/reencode. It is Admin-only and never
// automatic: the operator triggers it once after the alpha-quality rollout to
// rewrite every stored original and variant in place at identical dimensions.
// A non-admin caller gets 403 (401 when unauthenticated) and nothing is
// rewritten. Success returns {processed, skipped, bytesBefore, bytesAfter}.
func (h *MediaHandler) Reencode(w http.ResponseWriter, r *http.Request) {
	if _, ok := authenticatedUserID(r); !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}
	principal, _ := kernel.PrincipalFromContext(r.Context())
	if !principal.HasRole(adminRoleName) {
		httpx.Error(w, http.StatusForbidden, "FORBIDDEN", "Only administrators can re-encode media", nil)
		return
	}

	summary, err := h.mediaService.ReencodeLibrary(r.Context())
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	httpx.Success(w, summary)
}

// parseGenerateImageRequest decodes the prompt, sizing fields, optional
// reference media IDs, and optional reference files from a GenerateImage
// request. Multipart requests carry repeated "references" files plus text
// fields; JSON requests carry the same fields inline.
func (h *MediaHandler) parseGenerateImageRequest(
	w http.ResponseWriter,
	r *http.Request,
) (agentGenerateParams, bool) {
	contentType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if strings.TrimSpace(contentType) == "multipart/form-data" {
		return h.parseGenerateMultipartRequest(w, r)
	}

	var req GenerateImageRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid request body", nil)
		return agentGenerateParams{}, false
	}
	return agentGenerateParams{GenerateImageRequest: req}, true
}

// parseGenerateMultipartRequest decodes a multipart GenerateImage request.
func (h *MediaHandler) parseGenerateMultipartRequest(
	w http.ResponseWriter,
	r *http.Request,
) (agentGenerateParams, bool) {
	if err := r.ParseMultipartForm(maxGenerateMultipartBytes); err != nil {
		h.logger.Error("Failed to parse multipart form: %v", err)
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "failed to parse form data", nil)
		return agentGenerateParams{}, false
	}
	defer func() {
		if r.MultipartForm != nil {
			_ = r.MultipartForm.RemoveAll()
		}
	}()

	var formFiles []*multipart.FileHeader
	if r.MultipartForm != nil {
		formFiles = r.MultipartForm.File["references"]
	}
	if len(formFiles) > mediadomain.MaxImageReferences {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", fmt.Sprintf("up to %d reference images are allowed", mediadomain.MaxImageReferences), nil)
		return agentGenerateParams{}, false
	}

	references := make([]mediadomain.ImageReference, 0, len(formFiles))
	for _, header := range formFiles {
		reference, ok := readAgentImageReference(w, header)
		if !ok {
			return agentGenerateParams{}, false
		}
		references = append(references, reference)
	}

	og := false
	if raw := r.FormValue("og"); raw != "" {
		parsed, err := strconv.ParseBool(raw)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid og value. Use true or false", nil)
			return agentGenerateParams{}, false
		}
		og = parsed
	}

	width := 0
	if raw := r.FormValue("width"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid width value. Use an integer", nil)
			return agentGenerateParams{}, false
		}
		width = parsed
	}
	height := 0
	if raw := r.FormValue("height"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid height value. Use an integer", nil)
			return agentGenerateParams{}, false
		}
		height = parsed
	}

	var referenceMediaIDs []int
	if r.MultipartForm != nil {
		parsedIDs, ok := parseAgentReferenceMediaIDs(r.MultipartForm.Value["referenceMediaIds"])
		if !ok {
			httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "invalid referenceMediaIds value. Use comma-separated integer IDs", nil)
			return agentGenerateParams{}, false
		}
		referenceMediaIDs = parsedIDs
	}

	return agentGenerateParams{
		GenerateImageRequest: GenerateImageRequest{
			Prompt:            r.FormValue("prompt"),
			OG:                og,
			AspectRatio:       r.FormValue("aspectRatio"),
			Width:             width,
			Height:            height,
			ReferenceMediaIDs: referenceMediaIDs,
		},
		references: references,
	}, true
}

// GenerateImage handles POST /api/v1/media/generate (agent realm). It accepts
// the same JSON shape as the browser realm plus optional multipart reference
// files, then delegates sizing, generation, cropping, and persistence to the
// domain service so both realms behave identically.
func (h *MediaHandler) GenerateImage(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}
	if _, ok := authenticatedUserID(r); !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "User not authenticated", nil)
		return
	}
	if !h.uploadAllowed(r) {
		httpx.Error(w, http.StatusForbidden, "FORBIDDEN", "Your role cannot manage media", nil)
		return
	}
	if !h.mediaService.IsImageGenerationEnabled() {
		httpx.Error(w, http.StatusServiceUnavailable, "NOT_CONFIGURED", "AI image generation is not configured", nil)
		return
	}

	req, ok := h.parseGenerateImageRequest(w, r)
	if !ok {
		return
	}

	prompt := strings.TrimSpace(req.Prompt)
	if prompt == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "prompt is required", nil)
		return
	}
	if utf8.RuneCountInString(prompt) > maxAIPromptLength {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "prompt must be at most 1000 characters", nil)
		return
	}

	size, err := mediadomain.NewGenerationSize(req.AspectRatio, req.Width, req.Height, req.OG)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}
	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	generated, err := h.mediaService.GenerateImage(ctx, mediadomain.GenerateImageRequest{
		Prompt:            prompt,
		References:        req.references,
		ReferenceMediaIDs: req.ReferenceMediaIDs,
		Size:              size,
	}, principal)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	httpx.Success(w, NewMediaResponse(generated))
}

// NewMediaHandler constructs a MediaHandler backed by the given media service. A nil logger
// degrades to the kernel stderr sink so the handler is safe to construct in any context (mirrors
// NewContentHandler).
func NewMediaHandler(s MediaService, logger kernel.Logger, opts ...MediaHandlerOption) *MediaHandler {
	if logger == nil {
		logger = kernel.DefaultLogger()
	}
	h := &MediaHandler{
		mediaService: s,
		logger:       logger,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}
