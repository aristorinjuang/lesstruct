package api_test

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/jobs"
	"github.com/aristorinjuang/lesstruct/modules/themegen/api"
	apimocks "github.com/aristorinjuang/lesstruct/modules/themegen/api/mocks"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestThemGenHandlerRevise(t *testing.T) {
	revision := themegendomain.NewRevision(2, time.Now().UTC(), []string{"smaller header"})

	tests := []struct {
		name     string
		body     string
		prefer   string
		setup    func(svc *apimocks.MockThemeService)
		wantCode int
		wantBody string
		wantErr  bool
		theme    string
	}{
		{
			name: "success - wait returns revision",
			body: `{"feedback":["make the header smaller"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(testTheme(), themegendomain.NewValidationReport(true, nil), revision, nil).Once()
			},
			wantCode: http.StatusOK,
			wantBody: `"revision":2`,
		},
		{
			name: "error - unknown theme answers 404",
			body: `{"feedback":["x"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(themegendomain.Theme{}, themegendomain.ValidationReport{}, themegendomain.Revision{}, themegendomain.ErrThemeNotFound).Once()
			},
			wantCode: http.StatusNotFound,
			theme:    "missing-shop",
		},
		{
			name: "error - oversized previous file answers 422",
			body: `{"feedback":["x"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(themegendomain.Theme{}, themegendomain.ValidationReport{}, themegendomain.Revision{}, themegendomain.ErrReviseTooLarge).Once()
			},
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "revise_too_large",
		},
		{
			name: "error - theme not generated answers 422",
			body: `{"feedback":["x"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(themegendomain.Theme{}, themegendomain.ValidationReport{}, themegendomain.Revision{}, themegendomain.ErrThemeNotGenerated).Once()
			},
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "theme_not_generated",
		},
		{
			name: "error - no model answers 503",
			body: `{"feedback":["x"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(themegendomain.Theme{}, themegendomain.ValidationReport{}, themegendomain.Revision{}, themegendomain.ErrGenerationUnavailable).Once()
			},
			wantCode: http.StatusServiceUnavailable,
			wantBody: "generation_unavailable",
		},
		{
			name:     "error - empty feedback answers 422",
			body:     `{"feedback":[]}`,
			setup:    func(svc *apimocks.MockThemeService) {},
			wantCode: http.StatusUnprocessableEntity,
			wantBody: "invalid_feedback",
		},
		{
			name:     "error - unknown field answers 400",
			body:     `{"feedback":["x"],"bogus":true}`,
			setup:    func(svc *apimocks.MockThemeService) {},
			wantCode: http.StatusBadRequest,
			wantErr:  true,
		},
		{
			name: "error - live theme answers 409",
			body: `{"feedback":["x"]}`,
			setup: func(svc *apimocks.MockThemeService) {
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).Return(themegendomain.Theme{}, themegendomain.ValidationReport{}, themegendomain.Revision{}, themegendomain.ErrThemeActive).Once()
			},
			wantCode: http.StatusConflict,
			wantBody: "theme_active",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc := apimocks.NewMockThemeService(t)
			tt.setup(svc)
			h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil)
			name := tt.theme
			if name == "" {
				name = "candle-shop"
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/themegen/themes/"+name+"/revise", strings.NewReader(tt.body))
			req = withChiParam(withPrincipal(req), "name", name)
			if tt.prefer != "" {
				req.Header.Set("Prefer", tt.prefer)
			}
			w := httptest.NewRecorder()
			h.Revise(w, req)
			assert.Equal(t, tt.wantCode, w.Code)
			if tt.wantBody != "" {
				assert.Contains(t, w.Body.String(), tt.wantBody)
			}
		})
	}
}

func TestThemGenHandlerReviseAsync(t *testing.T) {
	tests := []struct {
		name    string
		run     func(t *testing.T)
		wantErr bool
	}{
		{
			name: "success - async 202 and status answers for revise job",
			run: func(t *testing.T) {
				svc := apimocks.NewMockThemeService(t)
				revision := themegendomain.NewRevision(2, time.Now().UTC(), nil)
				svc.EXPECT().Revise(mockAny(), mockAny(), mockAny(), mockAny()).
					Return(testTheme(), themegendomain.NewValidationReport(true, nil), revision, nil).Once()
				store := jobs.NewMemoryStore()
				h := api.NewThemGenHandler(svc, nil, nil, themegendomain.EditionBlog, nil, api.WithJobStore(store))

				req := httptest.NewRequest(http.MethodPost, "/api/v1/themegen/themes/candle-shop/revise", strings.NewReader(`{"feedback":["smaller"]}`))
				req.Header.Set("Prefer", "respond-async")
				req = withChiParam(withPrincipal(req), "name", "candle-shop")
				w := httptest.NewRecorder()
				h.Revise(w, req)
				require.Equal(t, http.StatusAccepted, w.Code)

				var accepted struct {
					Data struct {
						JobID string `json:"jobId"`
					} `json:"data"`
				}
				require.NoError(t, json.Unmarshal(w.Body.Bytes(), &accepted))
				done := themeWaitJob(t, store, accepted.Data.JobID, jobs.StateSucceeded)
				assert.Equal(t, "theme_revise", done.Kind)
				assert.Equal(t, 7860, done.BudgetSeconds)
				assert.Contains(t, string(done.Result), `"revision":2`)

				statusReq := withPrincipal(httptest.NewRequest(http.MethodGet, "/api/v1/themegen/generate/status/"+accepted.Data.JobID, nil))
				sw := httptest.NewRecorder()
				h.GenerateStatus(sw, statusReq)
				assert.Equal(t, http.StatusOK, sw.Code)
				assert.Contains(t, sw.Body.String(), accepted.Data.JobID)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, tt.run)
	}
}
