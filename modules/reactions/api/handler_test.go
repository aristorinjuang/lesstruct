package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/reactions/api"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/go-chi/chi/v5"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubReactionService struct {
	clapFunc          func(ctx context.Context, contentID int, userID int, count int) (*reactiondomain.Summary, error)
	setReadLaterFunc  func(ctx context.Context, contentID int, userID int, marked bool) (*reactiondomain.Summary, error)
	getSummaryFunc    func(ctx context.Context, contentID int, viewerID int) (*reactiondomain.Summary, error)
	listReadLaterFunc func(ctx context.Context, userID int, afterTime int64, afterID int, limit int) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error)
}

func (s *stubReactionService) Clap(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
) (*reactiondomain.Summary, error) {
	return s.clapFunc(ctx, contentID, userID, count)
}

func (s *stubReactionService) SetReadLater(
	ctx context.Context,
	contentID int,
	userID int,
	marked bool,
) (*reactiondomain.Summary, error) {
	return s.setReadLaterFunc(ctx, contentID, userID, marked)
}

func (s *stubReactionService) GetSummary(
	ctx context.Context,
	contentID int,
	viewerID int,
) (*reactiondomain.Summary, error) {
	return s.getSummaryFunc(ctx, contentID, viewerID)
}

func (s *stubReactionService) ListReadLater(
	ctx context.Context,
	userID int,
	afterTime int64,
	afterID int,
	limit int,
) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error) {
	return s.listReadLaterFunc(ctx, userID, afterTime, afterID, limit)
}

func staticContentResolver(ref api.ContentRef, err error) api.ContentResolver {
	return func(context.Context, string) (api.ContentRef, error) {
		return ref, err
	}
}

func withSlug(slug string, principal *kernel.Principal) (*http.Request, *httptest.ResponseRecorder, context.Context) {
	req := httptest.NewRequest(http.MethodGet, "/", nil)
	rctx := chi.NewRouteContext()
	rctx.URLParams.Add("slug", slug)
	ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
	if principal != nil {
		ctx = kernel.ContextWithPrincipal(ctx, *principal)
	}
	return req, httptest.NewRecorder(), ctx
}

func okSummary() *reactiondomain.Summary {
	return &reactiondomain.Summary{
		Claps:    10,
		Clappers: 3,
		MaxClaps: 20,
		Viewer: &reactiondomain.ViewerState{
			Claps:     2,
			ReadLater: true,
		},
	}
}

func TestHandler_GetPublicReactions(t *testing.T) {
	tests := []struct {
		name           string
		slug           string
		resolver       api.ContentResolver
		service        *stubReactionService
		expectedStatus int
		wantErrCode    string
	}{
		{
			name:     "success - returns counts",
			slug:     "hello",
			resolver: staticContentResolver(api.ContentRef{ID: 1}, nil),
			service: &stubReactionService{
				getSummaryFunc: func(context.Context, int, int) (*reactiondomain.Summary, error) {
					return &reactiondomain.Summary{Claps: 10, Clappers: 3, MaxClaps: 20}, nil
				},
			},
			expectedStatus: http.StatusOK,
		},
		{
			name:           "error - missing slug",
			slug:           "",
			resolver:       staticContentResolver(api.ContentRef{ID: 1}, nil),
			service:        &stubReactionService{},
			expectedStatus: http.StatusBadRequest,
			wantErrCode:    "VALIDATION_ERROR",
		},
		{
			name:           "error - content not found",
			slug:           "missing",
			resolver:       staticContentResolver(api.ContentRef{}, api.ErrContentNotFound),
			service:        &stubReactionService{},
			expectedStatus: http.StatusNotFound,
			wantErrCode:    "CONTENT_NOT_FOUND",
		},
		{
			name:     "error - disabled maps to 403",
			slug:     "hello",
			resolver: staticContentResolver(api.ContentRef{ID: 1}, nil),
			service: &stubReactionService{
				getSummaryFunc: func(context.Context, int, int) (*reactiondomain.Summary, error) {
					return nil, reactiondomain.ErrReactionsDisabled
				},
			},
			expectedStatus: http.StatusForbidden,
			wantErrCode:    "REACTIONS_DISABLED",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewReactionHandler(tt.service, tt.resolver)
			req, w, ctx := withSlug(tt.slug, nil)
			req = req.WithContext(ctx)
			handler.GetPublicReactions(w, req)
			assert.Equal(t, tt.expectedStatus, w.Code)
			if tt.wantErrCode != "" {
				var resp map[string]any
				require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
				errObj, _ := resp["error"].(map[string]any)
				assert.Equal(t, tt.wantErrCode, errObj["code"])
			}
		})
	}
}

func TestHandler_GetReactions(t *testing.T) {
	principal := &kernel.Principal{ID: "2", Username: "reader"}
	tests := []struct {
		name           string
		slug           string
		principal      *kernel.Principal
		resolver       api.ContentResolver
		service        *stubReactionService
		expectedStatus int
		wantViewer     bool
	}{
		{
			name:      "success - returns viewer",
			slug:      "hello",
			principal: principal,
			resolver:  staticContentResolver(api.ContentRef{ID: 1}, nil),
			service: &stubReactionService{
				getSummaryFunc: func(_ context.Context, contentID int, viewerID int) (*reactiondomain.Summary, error) {
					assert.Equal(t, 1, contentID)
					assert.Equal(t, 2, viewerID)
					return okSummary(), nil
				},
			},
			expectedStatus: http.StatusOK,
			wantViewer:     true,
		},
		{
			name:           "error - anonymous",
			slug:           "hello",
			principal:      nil,
			resolver:       staticContentResolver(api.ContentRef{ID: 1}, nil),
			service:        &stubReactionService{},
			expectedStatus: http.StatusUnauthorized,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewReactionHandler(tt.service, tt.resolver)
			req, w, ctx := withSlug(tt.slug, tt.principal)
			req = req.WithContext(ctx)
			handler.GetReactions(w, req)
			assert.Equal(t, tt.expectedStatus, w.Code)
		})
	}
}

func TestHandler_Clap(t *testing.T) {
	principal := &kernel.Principal{ID: "2", Username: "reader"}
	tests := []struct {
		name           string
		body           string
		principal      *kernel.Principal
		service        *stubReactionService
		expectedStatus int
		wantErrCode    string
	}{
		{
			name:      "success - claps",
			body:      `{"count":3}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(_ context.Context, _ int, _ int, count int) (*reactiondomain.Summary, error) {
					assert.Equal(t, 3, count)
					return okSummary(), nil
				},
			},
			expectedStatus: http.StatusOK,
		},
		{
			name:      "success - missing count defaults to 1",
			body:      `{}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(_ context.Context, _ int, _ int, count int) (*reactiondomain.Summary, error) {
					assert.Equal(t, 1, count)
					return okSummary(), nil
				},
			},
			expectedStatus: http.StatusOK,
		},
		{
			name:      "error - explicit count zero maps to 400",
			body:      `{"count":0}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(_ context.Context, _ int, _ int, count int) (*reactiondomain.Summary, error) {
					assert.Equal(t, 0, count)
					return nil, reactiondomain.ErrInvalidClapCount
				},
			},
			expectedStatus: http.StatusBadRequest,
			wantErrCode:    "VALIDATION_ERROR",
		},
		{
			name:      "error - count above max passes through to 400",
			body:      `{"count":11}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(_ context.Context, _ int, _ int, count int) (*reactiondomain.Summary, error) {
					assert.Equal(t, 11, count)
					return nil, reactiondomain.ErrInvalidClapCount
				},
			},
			expectedStatus: http.StatusBadRequest,
			wantErrCode:    "VALIDATION_ERROR",
		},
		{
			name:           "error - invalid body",
			body:           `invalid`,
			principal:      principal,
			service:        &stubReactionService{},
			expectedStatus: http.StatusBadRequest,
			wantErrCode:    "VALIDATION_ERROR",
		},
		{
			name:      "error - self clap maps to 403",
			body:      `{"count":1}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(context.Context, int, int, int) (*reactiondomain.Summary, error) {
					return nil, reactiondomain.ErrSelfClapNotAllowed
				},
			},
			expectedStatus: http.StatusForbidden,
			wantErrCode:    "SELF_CLAP_NOT_ALLOWED",
		},
		{
			name:      "error - invalid count maps to 400",
			body:      `{"count":1}`,
			principal: principal,
			service: &stubReactionService{
				clapFunc: func(context.Context, int, int, int) (*reactiondomain.Summary, error) {
					return nil, reactiondomain.ErrInvalidClapCount
				},
			},
			expectedStatus: http.StatusBadRequest,
			wantErrCode:    "VALIDATION_ERROR",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewReactionHandler(
				tt.service,
				staticContentResolver(api.ContentRef{ID: 1}, nil),
			)
			req := httptest.NewRequest(http.MethodPost, "/", bytes.NewReader([]byte(tt.body)))
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("slug", "hello")
			ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
			if tt.principal != nil {
				ctx = kernel.ContextWithPrincipal(ctx, *tt.principal)
			}
			req = req.WithContext(ctx)
			w := httptest.NewRecorder()
			handler.Clap(w, req)
			assert.Equal(t, tt.expectedStatus, w.Code)
			if tt.wantErrCode != "" {
				var resp map[string]any
				require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
				errObj, _ := resp["error"].(map[string]any)
				assert.Equal(t, tt.wantErrCode, errObj["code"])
			} else if tt.expectedStatus == http.StatusOK {
				var resp map[string]any
				require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
				data, _ := resp["data"].(map[string]any)
				require.NotNil(t, data)
				assert.Contains(t, data, "claps")
				assert.Contains(t, data, "clappers")
				assert.Contains(t, data, "maxClaps")
				assert.Contains(t, data, "viewer")
			}
		})
	}
}

func TestHandler_ReadLater(t *testing.T) {
	principal := &kernel.Principal{ID: "2", Username: "reader"}
	tests := []struct {
		name       string
		method     string
		wantMarked bool
	}{
		{
			name:       "success - mark",
			method:     "mark",
			wantMarked: true,
		},
		{
			name:       "success - unmark",
			method:     "unmark",
			wantMarked: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotMarked bool
			handler := api.NewReactionHandler(
				&stubReactionService{
					setReadLaterFunc: func(_ context.Context, _ int, _ int, marked bool) (*reactiondomain.Summary, error) {
						gotMarked = marked
						return okSummary(), nil
					},
				},
				staticContentResolver(api.ContentRef{ID: 1}, nil),
			)
			req := httptest.NewRequest(http.MethodPut, "/", nil)
			rctx := chi.NewRouteContext()
			rctx.URLParams.Add("slug", "hello")
			ctx := context.WithValue(req.Context(), chi.RouteCtxKey, rctx)
			ctx = kernel.ContextWithPrincipal(ctx, *principal)
			req = req.WithContext(ctx)
			w := httptest.NewRecorder()
			if tt.method == "mark" {
				handler.MarkReadLater(w, req)
			} else {
				handler.UnmarkReadLater(w, req)
			}
			assert.Equal(t, http.StatusOK, w.Code)
			assert.Equal(t, tt.wantMarked, gotMarked)
		})
	}
}

func TestHandler_GetMyReadLater(t *testing.T) {
	tests := []struct {
		name           string
		principal      *kernel.Principal
		cursor         string
		service        *stubReactionService
		expectedStatus int
		wantCursor     bool
	}{
		{
			name:      "success - returns list",
			principal: &kernel.Principal{ID: "2", Username: "reader"},
			cursor:    "",
			service: &stubReactionService{
				listReadLaterFunc: func(context.Context, int, int64, int, int) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error) {
					return []reactiondomain.MarkedItem{
						{
							ContentCard: reactiondomain.ContentCard{ContentID: 1, Slug: "a", Title: "A"},
							MarkedAt:    time.Unix(1700000000, 0).UTC(),
						},
					}, reactiondomain.ReadLaterKey{}, false, nil
				},
			},
			expectedStatus: http.StatusOK,
			wantCursor:     false,
		},
		{
			name:      "success - has more returns cursor",
			principal: &kernel.Principal{ID: "2", Username: "reader"},
			cursor:    "",
			service: &stubReactionService{
				listReadLaterFunc: func(context.Context, int, int64, int, int) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error) {
					return []reactiondomain.MarkedItem{}, reactiondomain.ReadLaterKey{Time: 1700000000, ContentID: 5}, true, nil
				},
			},
			expectedStatus: http.StatusOK,
			wantCursor:     true,
		},
		{
			name:           "error - anonymous",
			principal:      nil,
			cursor:         "",
			service:        &stubReactionService{},
			expectedStatus: http.StatusUnauthorized,
			wantCursor:     false,
		},
		{
			name:           "error - non-numeric principal",
			principal:      &kernel.Principal{ID: "not-a-number", Username: "reader"},
			cursor:         "",
			service:        &stubReactionService{},
			expectedStatus: http.StatusUnauthorized,
			wantCursor:     false,
		},
		{
			name:           "error - bad cursor",
			principal:      &kernel.Principal{ID: "2", Username: "reader"},
			cursor:         "!!!",
			service:        &stubReactionService{},
			expectedStatus: http.StatusBadRequest,
			wantCursor:     false,
		},
		{
			name:      "error - disabled maps to 403",
			principal: &kernel.Principal{ID: "2", Username: "reader"},
			cursor:    "",
			service: &stubReactionService{
				listReadLaterFunc: func(context.Context, int, int64, int, int) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error) {
					return nil, reactiondomain.ReadLaterKey{}, false, reactiondomain.ErrReactionsDisabled
				},
			},
			expectedStatus: http.StatusForbidden,
			wantCursor:     false,
		},
		{
			name:      "error - service failure maps to 500",
			principal: &kernel.Principal{ID: "2", Username: "reader"},
			cursor:    "",
			service: &stubReactionService{
				listReadLaterFunc: func(context.Context, int, int64, int, int) ([]reactiondomain.MarkedItem, reactiondomain.ReadLaterKey, bool, error) {
					return nil, reactiondomain.ReadLaterKey{}, false, errors.New("boom")
				},
			},
			expectedStatus: http.StatusInternalServerError,
			wantCursor:     false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.NewReactionHandler(
				tt.service,
				staticContentResolver(api.ContentRef{ID: 1}, nil),
			)
			target := "/api/v1/my-read-later"
			if tt.cursor != "" {
				target += "?cursor=" + tt.cursor
			}
			req := httptest.NewRequest(http.MethodGet, target, nil)
			if tt.principal != nil {
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), *tt.principal))
			}
			w := httptest.NewRecorder()
			handler.GetMyReadLater(w, req)
			assert.Equal(t, tt.expectedStatus, w.Code)
			if tt.expectedStatus == http.StatusOK && tt.wantCursor {
				var resp map[string]any
				require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
				meta, _ := resp["meta"].(map[string]any)
				require.NotNil(t, meta)
				pagination, _ := meta["pagination"].(map[string]any)
				require.NotNil(t, pagination)
				cursor, _ := pagination["nextCursor"].(string)
				assert.NotEmpty(t, cursor)
				assert.Equal(t, true, pagination["hasMore"])
			}
		})
	}
}
