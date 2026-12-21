package api_test

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/modules/posttypes-basic/api"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

// stubRuntimeRepo is an in-memory PostTypeRepository for the handler tests.
type stubRuntimeRepo struct {
	rows map[string]posttype.PostType
}

func (s *stubRuntimeRepo) List() ([]posttype.PostType, error) {
	out := make([]posttype.PostType, 0, len(s.rows))
	for _, pt := range s.rows {
		out = append(out, pt)
	}
	return out, nil
}

func (s *stubRuntimeRepo) Save(pt posttype.PostType) error {
	s.rows[pt.Slug] = pt
	return nil
}

func (s *stubRuntimeRepo) Delete(slug string) error {
	delete(s.rows, slug)
	return nil
}

// stubRuntimeCounter is an in-memory ContentCounter for the handler tests.
type stubRuntimeCounter struct {
	counts      map[string]int
	fieldCounts map[string]int
}

func (c *stubRuntimeCounter) CountByPostType(slug string) (int, error) {
	return c.counts[slug], nil
}

func (c *stubRuntimeCounter) CountFieldValues(slug string) (map[string]int, error) {
	counts := map[string]int{}
	for key, count := range c.fieldCounts {
		if field, ok := strings.CutPrefix(key, slug+"\x00"); ok {
			counts[field] = count
		}
	}
	return counts, nil
}

func newRuntimeStubs() (*stubRuntimeRepo, *stubRuntimeCounter) {
	return &stubRuntimeRepo{rows: map[string]posttype.PostType{}},
		&stubRuntimeCounter{counts: map[string]int{}, fieldCounts: map[string]int{}}
}

func newRuntimeService(repo *stubRuntimeRepo, counter *stubRuntimeCounter) *posttype.Service {
	return posttype.NewService(
		posttype.WithRepository(repo),
		posttype.WithContentCounter(counter),
	)
}

// recipeDefinition is one valid runtime definition used as a seed.
func recipeDefinition() posttype.PostType {
	return posttype.PostType{
		Name:     "Recipe",
		Slug:     "recipe",
		Supports: []string{"title", "content"},
		Fields: []customfield.FieldSchema{
			{Name: "Price", Slug: "price", Type: customfield.FieldTypeText},
		},
	}
}

func seedRecipe(t *testing.T, service *posttype.Service) {
	t.Helper()
	_, err := service.Create(recipeDefinition())
	require.NoError(t, err)
}

func validBody(slug string) string {
	return fmt.Sprintf(`{"name":"Type %s","slug":%q,"supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"}]}`, slug, slug)
}

func withSlug(req *http.Request, slug string) *http.Request {
	routeCtx := chi.NewRouteContext()
	routeCtx.URLParams.Add("slug", slug)
	return req.WithContext(context.WithValue(req.Context(), chi.RouteCtxKey, routeCtx))
}

func errorCode(t *testing.T, w *httptest.ResponseRecorder) string {
	t.Helper()
	envelope := decodeBody(t, w)
	errObj, ok := envelope["error"].(map[string]any)
	require.True(t, ok, "error envelope must carry an error object")
	code, _ := errObj["code"].(string)
	return code
}

// decodeBody decodes the recorder's JSON without consuming it for later
// assertions (the shared decodeEnvelope drains the buffer).
func decodeBody(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	var envelope map[string]any
	require.NoError(t, json.NewDecoder(strings.NewReader(w.Body.String())).Decode(&envelope))
	return envelope
}

func errorDetails(t *testing.T, w *httptest.ResponseRecorder) map[string]any {
	t.Helper()
	envelope := decodeBody(t, w)
	errObj, ok := envelope["error"].(map[string]any)
	require.True(t, ok, "error envelope must carry an error object")
	details, _ := errObj["details"].(map[string]any)
	return details
}

func TestHandler_CreatePostType(t *testing.T) {
	admin := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}
	editor := kernel.Principal{ID: "2", Username: "ed", Roles: []string{"Editor"}}

	tests := []struct {
		name        string
		setup       func(t *testing.T, service *posttype.Service)
		principal   kernel.Principal
		present     bool
		resolve     kernel.CapabilityResolver
		noRepo      bool
		body        string
		wantStatus  int
		wantCode    string
		wantFields  []string
		wantCreated bool
	}{
		{
			name:        "success - admin creates a runtime type",
			principal:   admin,
			present:     true,
			resolve:     adminOnly,
			body:        validBody("recipe"),
			wantStatus:  http.StatusCreated,
			wantCreated: true,
		},
		{
			name:       "error - non-admin is refused",
			principal:  editor,
			present:    true,
			resolve:    adminOnly,
			body:       validBody("recipe"),
			wantStatus: http.StatusForbidden,
			wantCode:   "INSUFFICIENT_PERMISSIONS",
		},
		{
			name:       "error - anonymous is refused",
			resolve:    adminOnly,
			body:       validBody("recipe"),
			wantStatus: http.StatusForbidden,
			wantCode:   "INSUFFICIENT_PERMISSIONS",
		},
		{
			name:       "error - nil resolver fails closed",
			principal:  admin,
			present:    true,
			resolve:    nil,
			body:       validBody("recipe"),
			wantStatus: http.StatusForbidden,
			wantCode:   "INSUFFICIENT_PERMISSIONS",
		},
		{
			name:       "error - reserved slug",
			setup:      func(*testing.T, *posttype.Service) {},
			principal:  admin,
			present:    true,
			resolve:    adminOnly,
			body:       validBody("admin"),
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "post_type_reserved",
		},
		{
			name: "error - existing slug",
			setup: func(t *testing.T, service *posttype.Service) {
				seedRecipe(t, service)
			},
			principal:  admin,
			present:    true,
			resolve:    adminOnly,
			body:       validBody("recipe"),
			wantStatus: http.StatusConflict,
			wantCode:   "post_type_exists",
		},
		{
			name:       "error - invalid definition lists each wrong field",
			principal:  admin,
			present:    true,
			resolve:    adminOnly,
			body:       `{"name":"","slug":"Bad Slug","supports":[]}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "post_type_invalid",
			wantFields: []string{"name", "slug", "supports"},
		},
		{
			name:       "error - unknown field refused",
			principal:  admin,
			present:    true,
			resolve:    adminOnly,
			body:       `{"name":"Recipe","slug":"recipe","supports":["title"],"source":"builtin"}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "post_type_invalid",
		},
		{
			name:       "error - runtime types off answers 404",
			principal:  admin,
			present:    true,
			resolve:    adminOnly,
			noRepo:     true,
			body:       validBody("recipe"),
			wantStatus: http.StatusNotFound,
			wantCode:   "post_type_runtime_disabled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newRuntimeStubs()
			var service *posttype.Service
			if tt.noRepo {
				service = posttype.NewService()
			} else {
				service = newRuntimeService(repo, counter)
			}
			if tt.setup != nil {
				tt.setup(t, service)
			}
			handler := api.New(service, true, tt.resolve, nil)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/post_types", strings.NewReader(tt.body))
			if tt.present {
				req = withPrincipal(req, tt.principal)
			}
			w := httptest.NewRecorder()
			handler.CreatePostType(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}
			for _, field := range tt.wantFields {
				fields, _ := errorDetails(t, w)["fields"].(map[string]any)
				assert.Contains(t, fields, field)
			}
			if tt.wantCreated {
				envelope := decodeBody(t, w)
				data, ok := envelope["data"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "recipe", data["slug"])
				assert.Equal(t, "runtime", data["source"])
				_, err := service.GetBySlug("recipe")
				require.NoError(t, err)
			}
		})
	}
}

func TestHandler_UpdatePostType(t *testing.T) {
	admin := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}
	editor := kernel.Principal{ID: "2", Username: "ed", Roles: []string{"Editor"}}

	tests := []struct {
		name       string
		setup      func(t *testing.T, service *posttype.Service, counter *stubRuntimeCounter)
		principal  kernel.Principal
		body       string
		slug       string
		wantStatus int
		wantCode   string
		wantCount  float64
	}{
		{
			name: "success - admin updates a runtime type",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				seedRecipe(t, service)
			},
			principal:  admin,
			slug:       "recipe",
			body:       `{"name":"Recipe Box","slug":"recipe","supports":["title","content"],"fields":[{"name":"Price","slug":"price","type":"text"}]}`,
			wantStatus: http.StatusOK,
		},
		{
			name:       "error - unknown slug",
			setup:      func(*testing.T, *posttype.Service, *stubRuntimeCounter) {},
			principal:  admin,
			slug:       "ghost",
			body:       validBody("ghost"),
			wantStatus: http.StatusNotFound,
			wantCode:   "post_type_not_found",
		},
		{
			name: "error - config type is read-only",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				pt := recipeDefinition()
				pt.Source = posttype.SourceConfig
				require.NoError(t, service.Register(pt))
			},
			principal:  admin,
			slug:       "recipe",
			body:       validBody("recipe"),
			wantStatus: http.StatusForbidden,
			wantCode:   "post_type_read_only",
		},
		{
			name: "error - explicitly removing a field with values carries the count",
			setup: func(t *testing.T, service *posttype.Service, counter *stubRuntimeCounter) {
				seedRecipe(t, service)
				counter.fieldCounts["recipe\x00price"] = 3
			},
			principal:  admin,
			slug:       "recipe",
			body:       `{"name":"Recipe","slug":"recipe","supports":["title"],"fields":[]}`,
			wantStatus: http.StatusConflict,
			wantCode:   "post_type_has_content",
			wantCount:  3,
		},
		{
			name: "success - omitted fields are kept on a rename-only update",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				seedRecipe(t, service)
			},
			principal:  admin,
			slug:       "recipe",
			body:       `{"name":"Recipe Box","slug":"recipe","supports":["title","content"]}`,
			wantStatus: http.StatusOK,
		},
		{
			name: "error - non-admin is refused",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				seedRecipe(t, service)
			},
			principal:  editor,
			slug:       "recipe",
			body:       validBody("recipe"),
			wantStatus: http.StatusForbidden,
			wantCode:   "INSUFFICIENT_PERMISSIONS",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newRuntimeStubs()
			service := newRuntimeService(repo, counter)
			if tt.setup != nil {
				tt.setup(t, service, counter)
			}
			handler := api.New(service, true, adminOnly, nil)

			req := withSlug(httptest.NewRequest(http.MethodPut, "/api/v1/post_types/"+tt.slug, strings.NewReader(tt.body)), tt.slug)
			req = withPrincipal(req, tt.principal)
			w := httptest.NewRecorder()
			handler.UpdatePostType(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}
			if tt.wantCount > 0 {
				details := errorDetails(t, w)
				assert.Equal(t, tt.wantCount, details["count"])
				assert.Equal(t, "price", details["field"])
			}
			if tt.wantStatus == http.StatusOK {
				envelope := decodeBody(t, w)
				data, ok := envelope["data"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, "runtime", data["source"])
			}
		})
	}
}

func TestHandler_UpdatePostTypeOmittedSlugFields(t *testing.T) {
	tests := []struct {
		name            string
		body            string
		wantFields      []string
		wantAbsentField string
	}{
		{
			name:            "error - omitted slug is not reported when another field fails",
			body:            `{"name":"","supports":["title"]}`,
			wantFields:      []string{"name"},
			wantAbsentField: "slug",
		},
		{
			name:            "error - slug change is reported on the slug field",
			body:            `{"name":"Recipe","slug":"recipe-box","supports":["title"]}`,
			wantFields:      []string{"slug"},
			wantAbsentField: "name",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newRuntimeStubs()
			service := newRuntimeService(repo, counter)
			seedRecipe(t, service)
			handler := api.New(service, true, adminOnly, nil)

			req := withSlug(httptest.NewRequest(http.MethodPut, "/api/v1/post_types/recipe", strings.NewReader(tt.body)), "recipe")
			req = withPrincipal(req, kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}})
			w := httptest.NewRecorder()
			handler.UpdatePostType(w, req)

			assert.Equal(t, http.StatusUnprocessableEntity, w.Code)
			assert.Equal(t, "post_type_invalid", errorCode(t, w))
			fields, _ := errorDetails(t, w)["fields"].(map[string]any)
			for _, field := range tt.wantFields {
				assert.Contains(t, fields, field)
			}
			assert.NotContains(t, fields, tt.wantAbsentField)
		})
	}
}

func TestHandler_DeletePostType(t *testing.T) {
	admin := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}

	tests := []struct {
		name           string
		setup          func(t *testing.T, service *posttype.Service, counter *stubRuntimeCounter)
		noRepo         bool
		slug           string
		wantStatus     int
		wantCode       string
		wantCount      float64
		wantReferences []string
	}{
		{
			name: "success - empty type is deleted",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				seedRecipe(t, service)
			},
			slug:       "recipe",
			wantStatus: http.StatusNoContent,
		},
		{
			name: "error - type still has content",
			setup: func(t *testing.T, service *posttype.Service, counter *stubRuntimeCounter) {
				seedRecipe(t, service)
				counter.counts["recipe"] = 2
			},
			slug:       "recipe",
			wantStatus: http.StatusConflict,
			wantCode:   "post_type_has_content",
			wantCount:  2,
		},
		{
			name: "error - type still referenced by configuration",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				seedRecipe(t, service)
				posttype.WithReferenceChecker(func(string) ([]string, error) {
					return []string{"[reactions]"}, nil
				})(service)
			},
			slug:           "recipe",
			wantStatus:     http.StatusConflict,
			wantCode:       "post_type_referenced",
			wantReferences: []string{"[reactions]"},
		},
		{
			name:       "error - built-in is read-only",
			setup:      func(*testing.T, *posttype.Service, *stubRuntimeCounter) {},
			slug:       "post",
			wantStatus: http.StatusForbidden,
			wantCode:   "post_type_read_only",
		},
		{
			name:       "error - unknown slug",
			setup:      func(*testing.T, *posttype.Service, *stubRuntimeCounter) {},
			slug:       "ghost",
			wantStatus: http.StatusNotFound,
			wantCode:   "post_type_not_found",
		},
		{
			name: "error - runtime types off answers 404",
			setup: func(t *testing.T, service *posttype.Service, _ *stubRuntimeCounter) {
				pt := recipeDefinition()
				pt.Source = posttype.SourceRuntime
				require.NoError(t, service.Register(pt))
			},
			noRepo:     true,
			slug:       "recipe",
			wantStatus: http.StatusNotFound,
			wantCode:   "post_type_runtime_disabled",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newRuntimeStubs()
			var service *posttype.Service
			if tt.noRepo {
				service = posttype.NewService()
			} else {
				service = newRuntimeService(repo, counter)
			}
			if tt.setup != nil {
				tt.setup(t, service, counter)
			}
			handler := api.New(service, true, adminOnly, nil)

			req := withSlug(httptest.NewRequest(http.MethodDelete, "/api/v1/post_types/"+tt.slug, nil), tt.slug)
			req = withPrincipal(req, admin)
			w := httptest.NewRecorder()
			handler.DeletePostType(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			if tt.wantCode != "" {
				assert.Equal(t, tt.wantCode, errorCode(t, w))
			}
			if tt.wantCount > 0 {
				assert.Equal(t, tt.wantCount, errorDetails(t, w)["count"])
			}
			if len(tt.wantReferences) > 0 {
				got, _ := errorDetails(t, w)["references"].([]any)
				want := make([]any, len(tt.wantReferences))
				for i, ref := range tt.wantReferences {
					want[i] = ref
				}
				assert.Equal(t, want, got)
				assert.Equal(t, "recipe", errorDetails(t, w)["slug"])
			}
			if tt.wantStatus == http.StatusNoContent {
				_, err := service.GetBySlug(tt.slug)
				assert.ErrorIs(t, err, posttype.ErrPostTypeNotFound)
				assert.Empty(t, w.Body.String())
			}
		})
	}
}

func TestHandler_CreatePostTypeMalformedBody(t *testing.T) {
	tests := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "error - malformed JSON",
			body:       `{"name":`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "post_type_invalid",
		},
		{
			name:       "error - trailing data",
			body:       `{"name":"Recipe","slug":"recipe","supports":["title"]} {"extra":true}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "post_type_invalid",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo, counter := newRuntimeStubs()
			handler := api.New(newRuntimeService(repo, counter), true, adminOnly, nil)

			req := withPrincipal(
				httptest.NewRequest(http.MethodPost, "/api/v1/post_types", strings.NewReader(tt.body)),
				kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}},
			)
			w := httptest.NewRecorder()
			handler.CreatePostType(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Equal(t, tt.wantCode, errorCode(t, w))
		})
	}
}

// stubErrPostTypeService is a PostTypeServiceInterface whose Update
// returns one preset error, for mapping sentinels the real service
// only returns under races or count failures.
type stubErrPostTypeService struct {
	err error
}

func (s stubErrPostTypeService) GetAll() []posttype.PostType { return nil }

func (s stubErrPostTypeService) GetBySlug(string) (posttype.PostType, error) {
	return posttype.PostType{}, nil
}

func (s stubErrPostTypeService) Register(posttype.PostType) error { return nil }

func (s stubErrPostTypeService) Create(posttype.PostType) (posttype.PostType, error) {
	return posttype.PostType{}, nil
}

func (s stubErrPostTypeService) Update(string, posttype.PostType) (posttype.PostType, error) {
	return posttype.PostType{}, s.err
}

func (s stubErrPostTypeService) Delete(string) error { return nil }

func (s stubErrPostTypeService) GetUserFields() []customfield.FieldSchema { return nil }

func (s stubErrPostTypeService) GetUserSystemFields() []customfield.FieldSchema { return nil }

func TestHandler_PostTypeChangedAndCountUnavailable(t *testing.T) {
	admin := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}

	tests := []struct {
		name       string
		err        error
		wantStatus int
		wantCode   string
	}{
		{
			name:       "error - changed since read answers 409",
			err:        fmt.Errorf("post type %q: %w", "recipe", posttype.ErrPostTypeChanged),
			wantStatus: http.StatusConflict,
			wantCode:   "post_type_changed",
		},
		{
			name:       "error - count failure answers 503",
			err:        fmt.Errorf("counting field values for post type %q: %w: %w", "recipe", posttype.ErrPostTypeCountUnavailable, errors.New("boom")),
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "post_type_count_unavailable",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			handler := api.New(stubErrPostTypeService{err: tt.err}, true, adminOnly, nil)

			req := withSlug(httptest.NewRequest(http.MethodPut, "/api/v1/post_types/recipe", strings.NewReader(validBody("recipe"))), "recipe")
			req = withPrincipal(req, admin)
			w := httptest.NewRecorder()
			handler.UpdatePostType(w, req)

			assert.Equal(t, tt.wantStatus, w.Code)
			assert.Equal(t, tt.wantCode, errorCode(t, w))
		})
	}
}
