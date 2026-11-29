package api

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"strconv"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/go-chi/chi/v5"
)

// ErrContentNotFound is returned by the ContentResolver when no published
// content matches the slug. Core translates the content lookup failure to it
// so this package never imports the content domain.
var ErrContentNotFound = errors.New("reactions: content not found")

func principalID(principal kernel.Principal) (int, error) {
	userID, err := strconv.Atoi(principal.ID)
	if err != nil {
		return 0, fmt.Errorf("invalid principal ID %q: %w", principal.ID, kernel.ErrInvalidPrincipalID)
	}
	return userID, nil
}

func handleReactionError(w http.ResponseWriter, err error) {
	statusCode := http.StatusInternalServerError
	code := "INTERNAL_ERROR"
	message := "An internal error occurred"
	switch {
	case errors.Is(err, kernel.ErrInvalidPrincipalID):
		statusCode = http.StatusUnauthorized
		code = "UNAUTHORIZED"
		message = "Authentication required"
	case errors.Is(err, ErrContentNotFound),
		errors.Is(err, reactiondomain.ErrContentNotFound):
		statusCode = http.StatusNotFound
		code = "CONTENT_NOT_FOUND"
		message = "Content not found"
	case errors.Is(err, reactiondomain.ErrInvalidClapCount),
		errors.Is(err, ErrInvalidCursor):
		statusCode = http.StatusBadRequest
		code = "VALIDATION_ERROR"
		message = err.Error()
	case errors.Is(err, reactiondomain.ErrReactionsDisabled):
		statusCode = http.StatusForbidden
		code = "REACTIONS_DISABLED"
		message = "Reactions are not enabled for this content"
	case errors.Is(err, reactiondomain.ErrSelfClapNotAllowed):
		statusCode = http.StatusForbidden
		code = "SELF_CLAP_NOT_ALLOWED"
		message = "Cannot clap your own post"
	}
	httpx.Error(w, statusCode, code, message, nil)
}

func resolveContent(
	w http.ResponseWriter,
	r *http.Request,
	resolve ContentResolver,
	slug string,
) (ContentRef, bool) {
	ref, err := resolve(r.Context(), slug)
	if err != nil {
		if errors.Is(err, ErrContentNotFound) {
			httpx.Error(w, http.StatusNotFound, "CONTENT_NOT_FOUND", "Content not found", nil)
			return ContentRef{}, false
		}
		handleReactionError(w, err)
		return ContentRef{}, false
	}
	return ref, true
}

// ContentRef is the reaction-relevant projection of a published content item.
type ContentRef struct {
	ID int
}

// ContentResolver resolves a published slug to its reaction-relevant facts.
// Core satisfies it with a closure over the content service (which cannot be
// imported here); tests stub it with a func literal.
type ContentResolver func(ctx context.Context, slug string) (ContentRef, error)

// ReactionService is the narrow slice of reaction operations this handler
// depends on. *reactiondomain.Service satisfies it.
type ReactionService interface {
	Clap(
		ctx context.Context,
		contentID int,
		userID int,
		count int,
	) (*reactiondomain.Summary, error)
	SetReadLater(
		ctx context.Context,
		contentID int,
		userID int,
		marked bool,
	) (*reactiondomain.Summary, error)
	GetSummary(
		ctx context.Context,
		contentID int,
		viewerUserID int,
	) (*reactiondomain.Summary, error)
	ListReadLater(
		ctx context.Context,
		userID int,
		afterTime int64,
		afterContentID int,
		limit int,
	) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error)
}

// ReactionHandler serves the reaction HTTP surface.
type ReactionHandler struct {
	service ReactionService
	content ContentResolver
}

// GetPublicReactions serves clap counts only, with no viewer state.
func (h *ReactionHandler) GetPublicReactions(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Slug is required", nil)
		return
	}
	content, ok := resolveContent(w, r, h.content, slug)
	if !ok {
		return
	}
	summary, err := h.service.GetSummary(r.Context(), content.ID, 0)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	httpx.Success(w, newSummaryResponse(summary))
}

// GetReactions serves counts plus the viewer's own state.
func (h *ReactionHandler) GetReactions(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Slug is required", nil)
		return
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}
	userID, err := principalID(principal)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	content, ok := resolveContent(w, r, h.content, slug)
	if !ok {
		return
	}
	summary, err := h.service.GetSummary(r.Context(), content.ID, userID)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	httpx.Success(w, newSummaryResponse(summary))
}

// Clap adds claps to the reader's row.
func (h *ReactionHandler) Clap(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Slug is required", nil)
		return
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}
	userID, err := principalID(principal)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	var req ClapRequest
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid request body", nil)
		return
	}
	count := 1
	if req.Count != nil {
		count = *req.Count
	}
	content, ok := resolveContent(w, r, h.content, slug)
	if !ok {
		return
	}
	summary, err := h.service.Clap(r.Context(), content.ID, userID, count)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	httpx.Success(w, newSummaryResponse(summary))
}

// MarkReadLater marks a post as Read Later.
func (h *ReactionHandler) MarkReadLater(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Slug is required", nil)
		return
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}
	userID, err := principalID(principal)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	content, ok := resolveContent(w, r, h.content, slug)
	if !ok {
		return
	}
	summary, err := h.service.SetReadLater(r.Context(), content.ID, userID, true)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	httpx.Success(w, newSummaryResponse(summary))
}

// UnmarkReadLater removes the Read Later mark (idempotent).
func (h *ReactionHandler) UnmarkReadLater(w http.ResponseWriter, r *http.Request) {
	slug := chi.URLParam(r, "slug")
	if slug == "" {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Slug is required", nil)
		return
	}
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}
	userID, err := principalID(principal)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	content, ok := resolveContent(w, r, h.content, slug)
	if !ok {
		return
	}
	summary, err := h.service.SetReadLater(r.Context(), content.ID, userID, false)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	httpx.Success(w, newSummaryResponse(summary))
}

// GetMyReadLater serves the reader's reading list newest-first.
func (h *ReactionHandler) GetMyReadLater(w http.ResponseWriter, r *http.Request) {
	principal, ok := kernel.PrincipalFromContext(r.Context())
	if !ok {
		httpx.Error(w, http.StatusUnauthorized, "UNAUTHORIZED", "Authentication required", nil)
		return
	}
	userID, err := principalID(principal)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	limit := httpx.ParseListLimit(r)
	afterTime, afterID, err := DecodeCursor(r.URL.Query().Get("cursor"))
	if err != nil {
		httpx.Error(w, http.StatusBadRequest, "VALIDATION_ERROR", "Invalid cursor", nil)
		return
	}
	items, next, hasMore, err := h.service.ListReadLater(r.Context(), userID, afterTime, afterID, limit)
	if err != nil {
		handleReactionError(w, err)
		return
	}
	nextCursor := ""
	if hasMore {
		nextCursor = EncodeCursor(next.Time, next.ContentID)
	}
	httpx.SuccessList(
		w,
		newReadLaterListResponse(items),
		httpx.ListMeta{
			Pagination: httpx.Pagination{NextCursor: nextCursor, HasMore: hasMore},
		},
	)
}

// NewReactionHandler constructs a ReactionHandler.
func NewReactionHandler(
	service ReactionService,
	content ContentResolver,
) *ReactionHandler {
	return &ReactionHandler{
		service: service,
		content: content,
	}
}
