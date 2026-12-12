package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	media "github.com/aristorinjuang/lesstruct/modules/media/domain"
)

const (
	mediaSearchParam     = "search"
	mediaDateFilterParam = "date_filter"
	maxAIPromptLength    = 1000
	// maxGenerateMultipartBytes caps AI image generation requests carrying
	// reference images (3 x 10MB references plus form overhead).
	maxGenerateMultipartBytes = 32 << 20
)

// generateImageRequest is the JSON body for the GenerateImage endpoint.
type generateImageRequest struct {
	Prompt            string `json:"prompt"`
	OG                bool   `json:"og"`
	AspectRatio       string `json:"aspectRatio"`
	Width             int    `json:"width"`
	Height            int    `json:"height"`
	ReferenceMediaIDs []int  `json:"referenceMediaIds"`
}

// generateImageParams carries a decoded GenerateImage request.
type generateImageParams struct {
	prompt            string
	references        []media.ImageReference
	referenceMediaIDs []int
	og                bool
	aspectRatio       string
	width             int
	height            int
}

// handleMediaError maps a media-domain error to the browser error envelope.
// Server-side failures (status 500) are logged exactly once here, so a host
// that wires the handler without a log sink still leaves a trace via the
// handler's DefaultLogger fallback. Callers must not log before calling.
func handleMediaError(w http.ResponseWriter, logger kernel.Logger, err error) {
	if dupErr, ok := errors.AsType[*media.DuplicateMediaError](err); ok {
		sendSuccessResponse(w, http.StatusOK, map[string]any{
			"existingMedia": dupErr.Existing,
			"duplicate":     true,
		})
		return
	}

	statusCode := http.StatusInternalServerError
	code := "internal_error"
	message := "An internal error occurred"
	var details any

	switch {
	case errors.Is(err, kernel.ErrInvalidPrincipalID):
		statusCode = http.StatusBadRequest
		code = "invalid_user_id"
		message = "Invalid user ID"
	case errors.Is(err, media.ErrPrivacyScanFailed):
		statusCode = http.StatusInternalServerError
		code = "privacy_scan_failed"
		message = "Privacy scan failed. The upload was rejected and nothing was stored"
	case errors.Is(err, media.ErrStorageFailed):
		code = "storage_error"
		message = "Failed to store the uploaded file"
		details = map[string]any{"category": "storage"}
	case errors.Is(err, media.ErrDatabaseFailed):
		code = "database_error"
		message = "Failed to save the media record"
		details = map[string]any{"category": "database"}
	case errors.Is(err, media.ErrProcessingFailed):
		code = "processing_error"
		message = "Failed to process the uploaded image"
		details = map[string]any{"category": "processing"}
	case errors.Is(err, media.ErrInvalidFile), errors.Is(err, media.ErrInvalidMimeType), errors.Is(err, media.ErrInvalidFileContent):
		statusCode = http.StatusBadRequest
		code = "invalid_file"
		message = "Invalid file type. Please upload an image file (JPG, PNG, GIF, WebP)"
	case errors.Is(err, media.ErrFileTooLarge):
		statusCode = http.StatusBadRequest
		code = "file_too_large"
		message = "File size exceeds 10MB limit. Please upload a smaller image"
	case errors.Is(err, media.ErrInvalidAltText):
		statusCode = http.StatusBadRequest
		code = "invalid_alt_text"
		message = "Alt text is required and must be less than 500 characters"
	case errors.Is(err, media.ErrDuplicateMedia):
		statusCode = http.StatusConflict
		code = "duplicate_media"
		message = "Media already exists"
	case errors.Is(err, media.ErrMediaNotFound):
		statusCode = http.StatusNotFound
		code = "media_not_found"
		message = "Media not found"
	case errors.Is(err, media.ErrUnauthorized):
		statusCode = http.StatusForbidden
		code = "forbidden"
		message = "You are not authorized to perform this action"
	case errors.Is(err, media.ErrImageGenerationNotConfigured):
		statusCode = http.StatusServiceUnavailable
		code = "not_configured"
		message = "AI image generation is not configured"
	case errors.Is(err, media.ErrInvalidPrompt):
		statusCode = http.StatusBadRequest
		code = "invalid_prompt"
		message = "Prompt is required and must be less than 1000 characters"
	case errors.Is(err, media.ErrInvalidImageSize):
		statusCode = http.StatusBadRequest
		code = "invalid_image_size"
		message = "Invalid image size. Use one aspect-ratio preset, Open Graph, or custom width and height between 256 and 2048 pixels"
	case errors.Is(err, media.ErrTooManyImageReferences):
		statusCode = http.StatusBadRequest
		code = "invalid_references"
		message = fmt.Sprintf("Up to %d reference images are allowed", media.MaxImageReferences)
	case errors.Is(err, media.ErrImageReferencesNotSupported):
		statusCode = http.StatusBadRequest
		code = "references_not_supported"
		message = "The configured AI model does not support reference images"
	case errors.Is(err, media.ErrImageGenerationFailed):
		code = "generation_failed"
		message = "Failed to generate image"
	}

	if statusCode >= http.StatusInternalServerError {
		logger.Error("media handler error: %v", err)
	}

	sendErrorResponse(w, statusCode, code, message, details)
}

// parseReferenceMediaIDs parses comma-separated media IDs from one or more
// form values. It reports success alongside the parsed IDs.
func parseReferenceMediaIDs(values []string) ([]int, bool) {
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

type MediaServiceInterface interface {
	Upload(ctx context.Context, req media.UploadRequest) (*media.Media, error)
	ForceUpload(ctx context.Context, req media.UploadRequest) (*media.Media, error)
	GenerateFromBytes(ctx context.Context, imageBytes []byte, principal kernel.Principal, altText string, originalFilename string) (*media.Media, error)
	GenerateImage(ctx context.Context, req media.GenerateImageRequest, principal kernel.Principal) (*media.Media, error)
	IsImageGenerationEnabled() bool
	GetByID(ctx context.Context, id int) (*media.Media, error)
	Delete(ctx context.Context, id int, principal kernel.Principal) error
	SearchMediaByCursor(ctx context.Context, principal kernel.Principal, search string, dateFilter string, limit int, beforeID int) ([]*media.Media, error)
	Count(ctx context.Context, principal kernel.Principal, search string, dateFilter string) (int, error)
}

// RoleCapabilities is the narrow role-registry seam this handler depends on.
// Core satisfies it with an adapter over *role.Service (which cannot be
// imported here); the users module implements it natively when it lands.
type RoleCapabilities interface {
	CanMedia(name string) bool
}

// MediaHandlerOption configures a MediaHandler. A role service makes the media
// capabilities config-driven; without one every authenticated user may upload,
// generate, and delete media (the legacy behavior).
type MediaHandlerOption func(*MediaHandler)

// WithMediaRoleService attaches the config-driven role registry so upload, generate,
// and delete are gated by the caller's CanMedia capability.
func WithMediaRoleService(rs RoleCapabilities) MediaHandlerOption {
	return func(h *MediaHandler) {
		h.roleService = rs
	}
}

type MediaHandler struct {
	mediaService MediaServiceInterface
	logger       kernel.Logger
	roleService  RoleCapabilities
}

// mediaAllowed reports whether the caller's role may manage media. Without a
// role service every authenticated user may, matching the legacy behavior.
func (h *MediaHandler) mediaAllowed(r *http.Request) bool {
	if h.roleService == nil {
		return true
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		return false
	}
	return slices.ContainsFunc(principal.Roles, func(role string) bool {
		return h.roleService.CanMedia(role)
	})
}

// parseGenerateImageRequest decodes the prompt, optional reference images, and
// the Open Graph flag from a GenerateImage request. Reference images and the
// flag require multipart/form-data with a "prompt" field, repeated "references"
// files, and an optional "og" field; the legacy JSON body carries a prompt and
// an optional og flag only. It reports whether parsing succeeded, writing the
// error response itself on failure.
func (h *MediaHandler) parseGenerateImageRequest(
	w http.ResponseWriter,
	r *http.Request,
) (generateImageParams, bool) {
	contentType, _, _ := strings.Cut(r.Header.Get("Content-Type"), ";")
	if strings.TrimSpace(contentType) == "multipart/form-data" {
		return h.parseGenerateMultipartRequest(w, r)
	}

	var req generateImageRequest
	if err := json.NewDecoder(io.LimitReader(r.Body, 1<<20)).Decode(&req); err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid request body", nil)
		return generateImageParams{}, false
	}
	return generateImageParams{
		prompt:            req.Prompt,
		og:                req.OG,
		aspectRatio:       req.AspectRatio,
		width:             req.Width,
		height:            req.Height,
		referenceMediaIDs: req.ReferenceMediaIDs,
	}, true
}

// parseGenerateMultipartRequest decodes the prompt, reference images, and Open
// Graph flag from a multipart GenerateImage request.
func (h *MediaHandler) parseGenerateMultipartRequest(
	w http.ResponseWriter,
	r *http.Request,
) (generateImageParams, bool) {
	if err := r.ParseMultipartForm(maxGenerateMultipartBytes); err != nil {
		h.logger.Error("Failed to parse multipart form: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Failed to parse form data", nil)
		return generateImageParams{}, false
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
	if len(formFiles) > media.MaxImageReferences {
		sendErrorResponse(
			w,
			http.StatusBadRequest,
			"invalid_references",
			fmt.Sprintf("Up to %d reference images are allowed", media.MaxImageReferences),
			nil,
		)
		return generateImageParams{}, false
	}

	references := make([]media.ImageReference, 0, len(formFiles))
	for _, header := range formFiles {
		reference, ok := h.readImageReference(w, header)
		if !ok {
			return generateImageParams{}, false
		}
		references = append(references, reference)
	}

	og := false
	if raw := r.FormValue("og"); raw != "" {
		var err error
		og, err = strconv.ParseBool(raw)
		if err != nil {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid og value. Use true or false", nil)
			return generateImageParams{}, false
		}
	}

	aspectRatio := r.FormValue("aspectRatio")

	width := 0
	if raw := r.FormValue("width"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid width value. Use an integer", nil)
			return generateImageParams{}, false
		}
		width = parsed
	}
	height := 0
	if raw := r.FormValue("height"); raw != "" {
		parsed, err := strconv.Atoi(raw)
		if err != nil {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid height value. Use an integer", nil)
			return generateImageParams{}, false
		}
		height = parsed
	}

	var referenceMediaIDs []int
	if r.MultipartForm != nil {
		parsedIDs, ok := parseReferenceMediaIDs(r.MultipartForm.Value["referenceMediaIds"])
		if !ok {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Invalid referenceMediaIds value. Use comma-separated integer IDs", nil)
			return generateImageParams{}, false
		}
		referenceMediaIDs = parsedIDs
	}

	return generateImageParams{
		prompt:            r.FormValue("prompt"),
		references:        references,
		referenceMediaIDs: referenceMediaIDs,
		og:                og,
		aspectRatio:       aspectRatio,
		width:             width,
		height:            height,
	}, true
}

// readImageReference reads and validates a single reference image upload,
// reporting success and writing the error response itself on failure.
func (h *MediaHandler) readImageReference(
	w http.ResponseWriter,
	header *multipart.FileHeader,
) (media.ImageReference, bool) {
	file, err := header.Open()
	if err != nil {
		h.logger.Error("Failed to open reference image: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Failed to read reference image", nil)
		return media.ImageReference{}, false
	}
	defer func() { _ = file.Close() }()

	data, err := io.ReadAll(io.LimitReader(file, media.MaxFileSize+1))
	if err != nil {
		h.logger.Error("Failed to read reference image: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Failed to read reference image", nil)
		return media.ImageReference{}, false
	}

	reference, err := media.NewImageReference(data)
	if err != nil {
		h.logger.Error("Invalid reference image: %v", err)
		if errors.Is(err, media.ErrFileTooLarge) {
			sendErrorResponse(w, http.StatusBadRequest, "file_too_large", "Reference image exceeds 10MB limit. Please use a smaller image", nil)
		} else {
			sendErrorResponse(w, http.StatusBadRequest, "invalid_file", "Invalid reference image. Please use an image file (JPG, PNG, WebP)", nil)
		}
		return media.ImageReference{}, false
	}

	return reference, true
}

func (h *MediaHandler) Upload(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}

	userID, err := strconv.Atoi(principal.ID)
	if err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_user_id", "Invalid user ID", nil)
		return
	}

	if !h.mediaAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "forbidden", "Your role cannot manage media", nil)
		return
	}

	err = r.ParseMultipartForm(10 << 20)
	if err != nil {
		h.logger.Error("Failed to parse multipart form: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Failed to parse form data", nil)
		return
	}

	file, header, err := r.FormFile("image")
	if err != nil {
		h.logger.Error("Failed to get form file: %v", err)
		sendErrorResponse(w, http.StatusBadRequest, "invalid_request", "Image file is required", nil)
		return
	}
	defer func() { _ = file.Close() }()

	altText := r.FormValue("alt_text")

	req := media.UploadRequest{
		File:       file,
		FileHeader: header,
		UserID:     userID,
		AltText:    altText,
	}

	var uploadedMedia *media.Media
	if r.URL.Query().Get("force") == "true" {
		uploadedMedia, err = h.mediaService.ForceUpload(r.Context(), req)
	} else {
		uploadedMedia, err = h.mediaService.Upload(r.Context(), req)
	}
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	sendSuccessResponse(w, http.StatusCreated, uploadedMedia)
}

// GetMedia handles GET /api/v1/media (browser admin realm). Admins manage all
// site media; every other role is scoped to their own library so one account
// cannot inventory another's file paths, hashes, and original filenames. Rows
// come newest-first (id DESC) using opaque keyset (cursor) pagination — the
// SAME contract as the agent media list (bare data array + meta.pagination).
// It reuses the response package's cursor helpers and SuccessList/
// Pagination/ListMeta types so both auth realms share one envelope.
func (h *MediaHandler) GetMedia(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}

	limit := httpx.ParseListLimit(r)
	beforeID, err := httpx.DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_cursor", "Invalid cursor", nil)
		return
	}

	search := r.URL.Query().Get(mediaSearchParam)
	dateFilter := r.URL.Query().Get(mediaDateFilterParam)

	mediaList, err := h.mediaService.SearchMediaByCursor(
		r.Context(),
		principal,
		search,
		dateFilter,
		limit+1,
		beforeID,
	)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	hasMore := len(mediaList) > limit
	if hasMore {
		mediaList = mediaList[:limit]
	}
	nextCursor := ""
	if hasMore && len(mediaList) > 0 {
		nextCursor = httpx.EncodeCursor(mediaList[len(mediaList)-1].ID)
	}

	total, err := h.mediaService.Count(r.Context(), principal, search, dateFilter)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	httpx.SuccessList(
		w,
		mediaList,
		httpx.ListMeta{
			Pagination: httpx.Pagination{
				NextCursor: nextCursor,
				HasMore:    hasMore,
				Total:      &total,
			},
		},
	)
}

func (h *MediaHandler) GetMediaByID(w http.ResponseWriter, r *http.Request) {
	if _, ok := kernel.PrincipalFromContext(r.Context()); !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_media_id", "Invalid media ID", nil)
		return
	}

	mediaItem, err := h.mediaService.GetByID(r.Context(), id)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	sendSuccessResponse(w, http.StatusOK, mediaItem)
}

func (h *MediaHandler) DeleteMedia(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}

	if !h.mediaAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "forbidden", "Your role cannot manage media", nil)
		return
	}

	idStr := r.PathValue("id")
	id, err := strconv.Atoi(idStr)
	if err != nil {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_media_id", "Invalid media ID", nil)
		return
	}

	if err := h.mediaService.Delete(r.Context(), id, principal); err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	w.WriteHeader(http.StatusNoContent)
}

func (h *MediaHandler) GenerateImage(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		sendErrorResponse(w, http.StatusUnauthorized, "unauthorized", "User not authenticated", nil)
		return
	}

	if !h.mediaAllowed(r) {
		sendErrorResponse(w, http.StatusForbidden, "forbidden", "Your role cannot manage media", nil)
		return
	}

	if !h.mediaService.IsImageGenerationEnabled() {
		sendErrorResponse(w, http.StatusServiceUnavailable, "not_configured", "AI image generation is not configured", nil)
		return
	}

	params, ok := h.parseGenerateImageRequest(w, r)
	if !ok {
		return
	}

	prompt := strings.TrimSpace(params.prompt)
	if prompt == "" {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_prompt", "Prompt is required", nil)
		return
	}
	if utf8.RuneCountInString(prompt) > maxAIPromptLength {
		sendErrorResponse(w, http.StatusBadRequest, "invalid_prompt", "Prompt must be less than 1000 characters", nil)
		return
	}

	size, err := media.NewGenerationSize(params.aspectRatio, params.width, params.height, params.og)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	ctx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 2*time.Minute)
	defer cancel()
	generatedMedia, err := h.mediaService.GenerateImage(ctx, media.GenerateImageRequest{
		Prompt:            prompt,
		References:        params.references,
		ReferenceMediaIDs: params.referenceMediaIDs,
		Size:              size,
	}, principal)
	if err != nil {
		handleMediaError(w, h.logger, err)
		return
	}

	sendSuccessResponse(w, http.StatusCreated, generatedMedia)
}

func NewMediaHandler(
	mediaService MediaServiceInterface,
	logger kernel.Logger,
	opts ...MediaHandlerOption,
) *MediaHandler {
	if logger == nil {
		logger = kernel.DefaultLogger()
	}
	h := &MediaHandler{
		mediaService: mediaService,
		logger:       logger,
	}
	for _, opt := range opts {
		opt(h)
	}
	return h
}
