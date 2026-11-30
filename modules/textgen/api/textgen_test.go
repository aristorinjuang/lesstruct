package api_test

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/modules/textgen/api"
	apimocks "github.com/aristorinjuang/lesstruct/modules/textgen/api/mocks"
	textgendomain "github.com/aristorinjuang/lesstruct/modules/textgen/domain"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func validTipTapContentJSON() string {
	return `{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Hello world"}]}]}`
}

func buildEnhanceBody(content string) []byte {
	body := map[string]string{"content": content}
	b, _ := json.Marshal(body)
	return b
}

func buildEnhanceBodyWithFormat(content, format string) []byte {
	body := map[string]string{"content": content, "format": format}
	b, _ := json.Marshal(body)
	return b
}

func buildEnhanceBodyWithExisting(content, format, existingHTML string) []byte {
	body := map[string]string{"content": content, "format": format, "existingHtml": existingHTML}
	b, _ := json.Marshal(body)
	return b
}

func buildTranslateBody(content, sourceLang, targetLang string) []byte {
	body := map[string]string{
		"content":    content,
		"sourceLang": sourceLang,
		"targetLang": targetLang,
	}
	b, _ := json.Marshal(body)
	return b
}

func buildTranslateBodyWithFormat(content, sourceLang, targetLang, format string) []byte {
	body := map[string]string{
		"content":    content,
		"sourceLang": sourceLang,
		"targetLang": targetLang,
		"format":     format,
	}
	b, _ := json.Marshal(body)
	return b
}

func buildTranslateBodyWithMeta(content, sourceLang, targetLang, format, title, metaDescription string) []byte {
	body := map[string]string{
		"content":         content,
		"sourceLang":      sourceLang,
		"targetLang":      targetLang,
		"format":          format,
		"title":           title,
		"metaDescription": metaDescription,
	}
	b, _ := json.Marshal(body)
	return b
}

func TestTextGenHandler_Enhance(t *testing.T) {
	tests := []struct {
		name           string
		requestBody    []byte
		setupService   func(s *apimocks.MockTextGenerationService)
		expectedStatus int
		validateResp   func(*testing.T, map[string]any)
	}{
		{
			name:        "successful enhance tiptap",
			requestBody: buildEnhanceBody(validTipTapContentJSON()),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().EnhanceText(
					mock.Anything,
					validTipTapContentJSON(),
					"tiptap",
					"",
				).Return(textgendomain.NewEnhanceResult(
					`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Enhanced hello world"}]}]}`,
					"Enhanced Hello World",
					"A sharper hello to the world.",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.Equal(
					t,
					`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Enhanced hello world"}]}]}`,
					data["content"],
				)
				require.Equal(t, "Enhanced Hello World", data["title"])
				require.Equal(t, "A sharper hello to the world.", data["metaDescription"])
			},
		},
		{
			name:        "successful enhance html",
			requestBody: buildEnhanceBodyWithFormat("<p>Hello</p>", "html"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().EnhanceText(
					mock.Anything,
					"<p>Hello</p>",
					"html",
					"",
				).Return(textgendomain.NewEnhanceResult(
					"<style>.ls-test{color:red}</style><section class='ls-test'>Hello</section>",
					"",
					"",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
				_, hasTitle := data["title"]
				require.False(t, hasTitle, "html enhance must not return a title")
				_, hasMeta := data["metaDescription"]
				require.False(t, hasMeta, "html enhance must not return a meta description")
			},
		},
		{
			name:           "invalid request body",
			requestBody:    []byte(`not json`),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_request", err["code"])
			},
		},
		{
			name:           "empty content",
			requestBody:    buildEnhanceBody(""),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:           "whitespace only content",
			requestBody:    buildEnhanceBody("   "),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:        "content not valid json for tiptap",
			requestBody: buildEnhanceBody("this is not json"),
			setupService: func(s *apimocks.MockTextGenerationService) {
			},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:        "service returns error",
			requestBody: buildEnhanceBody(validTipTapContentJSON()),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().EnhanceText(
					mock.Anything,
					validTipTapContentJSON(),
					"tiptap",
					"",
				).Return(textgendomain.NewEnhanceResult("", "", ""), context.DeadlineExceeded)
			},
			expectedStatus: http.StatusInternalServerError,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "generation_failed", err["code"])
			},
		},
		{
			name:        "content too long",
			requestBody: buildEnhanceBody(strings.Repeat("a", 50001)),
			setupService: func(s *apimocks.MockTextGenerationService) {
			},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:           "invalid format",
			requestBody:    buildEnhanceBodyWithFormat("content", "xml"),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_format", err["code"])
			},
		},
		{
			name:        "html format allows non-json content",
			requestBody: buildEnhanceBodyWithFormat("A hero section with a gradient background", "html"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().EnhanceText(
					mock.Anything,
					"A hero section with a gradient background",
					"html",
					"",
				).Return(textgendomain.NewEnhanceResult(
					"<style>.ls-hero{background:linear-gradient(135deg,#fafafa,#f0f0f5)}</style><section class='ls-hero'>Hello</section>",
					"",
					"",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
			},
		},
		{
			name:        "html format with existing html for refinement",
			requestBody: buildEnhanceBodyWithExisting("Make the colors warmer", "html", "<section class='ls-test'>Hello</section>"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().EnhanceText(
					mock.Anything,
					"User instruction:\nMake the colors warmer\n\nExisting HTML to refine (treat it as authoritative structure — modify it according to the instruction, keep what already works, reuse its existing CSS custom properties and class names, and output the COMPLETE updated fragment):\n<section class='ls-test'>Hello</section>",
					"html",
					"",
				).Return(textgendomain.NewEnhanceResult(
					"<style>.ls-test{color:orange}</style><section class='ls-test'>Hello</section>",
					"",
					"",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockTextGenerationService(t)
			tt.setupService(mockService)

			handler := api.NewTextGenHandler(mockService, nil, nil)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/text/enhance", bytes.NewReader(tt.requestBody))
			req.Header.Set("Content-Type", "application/json")

			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"})
			req = req.WithContext(ctx)

			w := httptest.NewRecorder()
			handler.Enhance(w, req)

			require.Equal(t, tt.expectedStatus, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			if tt.validateResp != nil {
				tt.validateResp(t, resp)
			}
		})
	}
}

func TestTextGenHandler_Enhance_Unauthorized(t *testing.T) {
	mockService := apimocks.NewMockTextGenerationService(t)

	handler := api.NewTextGenHandler(mockService, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/text/enhance", bytes.NewReader(buildEnhanceBody(validTipTapContentJSON())))
	req.Header.Set("Content-Type", "application/json")

	// No user ID in context

	w := httptest.NewRecorder()
	handler.Enhance(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)

	var resp map[string]any
	err := json.NewDecoder(w.Body).Decode(&resp)
	require.NoError(t, err)

	errField, ok := resp["error"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "unauthorized", errField["code"])
}

func TestTextGenHandler_Translate(t *testing.T) {
	tests := []struct {
		name           string
		requestBody    []byte
		setupService   func(s *apimocks.MockTextGenerationService)
		expectedStatus int
		validateResp   func(*testing.T, map[string]any)
	}{
		{
			name:        "successful translate tiptap",
			requestBody: buildTranslateBody(validTipTapContentJSON(), "en", "fr"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().TranslateText(
					mock.Anything,
					validTipTapContentJSON(),
					"",
					"",
					"en",
					"fr",
					"tiptap",
				).Return(textgendomain.NewTranslateResult(
					`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Bonjour le monde"}]}]}`,
					"Bonjour le monde",
					"Un résumé plus net.",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.Equal(
					t,
					`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Bonjour le monde"}]}]}`,
					data["content"],
				)
				require.Equal(t, "Bonjour le monde", data["title"])
				require.Equal(t, "Un résumé plus net.", data["metaDescription"])
			},
		},
		{
			name:        "successful translate tiptap with title and meta description",
			requestBody: buildTranslateBodyWithMeta(validTipTapContentJSON(), "en", "fr", "tiptap", "Hello world", "A short summary."),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().TranslateText(
					mock.Anything,
					validTipTapContentJSON(),
					"Hello world",
					"A short summary.",
					"en",
					"fr",
					"tiptap",
				).Return(textgendomain.NewTranslateResult(
					`{"type":"doc","content":[{"type":"paragraph","content":[{"type":"text","text":"Bonjour le monde"}]}]}`,
					"Bonjour le monde",
					"Un court résumé.",
				), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
				require.Equal(t, "Bonjour le monde", data["title"])
				require.Equal(t, "Un court résumé.", data["metaDescription"])
			},
		},
		{
			name:        "successful translate html",
			requestBody: buildTranslateBodyWithFormat("<section>Hello world</section>", "en", "fr", "html"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().TranslateText(
					mock.Anything,
					"<section>Hello world</section>",
					"",
					"",
					"en",
					"fr",
					"html",
				).Return(textgendomain.NewTranslateResult("<section>Bonjour le monde</section>", "", ""), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
				_, hasTitle := data["title"]
				require.False(t, hasTitle, "html translate without seo must not return a title")
				_, hasMeta := data["metaDescription"]
				require.False(t, hasMeta, "html translate without seo must not return a meta description")
			},
		},
		{
			name:           "invalid request body",
			requestBody:    []byte(`not json`),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_request", err["code"])
			},
		},
		{
			name:           "empty content",
			requestBody:    buildTranslateBody("", "en", "fr"),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:           "empty source language",
			requestBody:    buildTranslateBody(validTipTapContentJSON(), "", "fr"),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_source_lang", err["code"])
			},
		},
		{
			name:           "empty target language",
			requestBody:    buildTranslateBody(validTipTapContentJSON(), "en", ""),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_target_lang", err["code"])
			},
		},
		{
			name:        "service returns error",
			requestBody: buildTranslateBody(validTipTapContentJSON(), "en", "fr"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().TranslateText(
					mock.Anything,
					validTipTapContentJSON(),
					"",
					"",
					"en",
					"fr",
					"tiptap",
				).Return(textgendomain.NewTranslateResult("", "", ""), context.DeadlineExceeded)
			},
			expectedStatus: http.StatusInternalServerError,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "generation_failed", err["code"])
			},
		},
		{
			name:        "content too long",
			requestBody: buildTranslateBody(strings.Repeat("a", 50001), "en", "fr"),
			setupService: func(s *apimocks.MockTextGenerationService) {
			},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_content", err["code"])
			},
		},
		{
			name:           "invalid format",
			requestBody:    buildTranslateBodyWithFormat("content", "en", "fr", "xml"),
			setupService:   func(s *apimocks.MockTextGenerationService) {},
			expectedStatus: http.StatusBadRequest,
			validateResp: func(t *testing.T, resp map[string]any) {
				err, ok := resp["error"].(map[string]any)
				require.True(t, ok, "expected error field")
				require.Equal(t, "invalid_format", err["code"])
			},
		},
		{
			name:        "html format allows non-json content",
			requestBody: buildTranslateBodyWithFormat("<section>Hello world</section>", "en", "fr", "html"),
			setupService: func(s *apimocks.MockTextGenerationService) {
				s.EXPECT().TranslateText(
					mock.Anything,
					"<section>Hello world</section>",
					"",
					"",
					"en",
					"fr",
					"html",
				).Return(textgendomain.NewTranslateResult("<section>Bonjour le monde</section>", "", ""), nil)
			},
			expectedStatus: http.StatusOK,
			validateResp: func(t *testing.T, resp map[string]any) {
				data, ok := resp["data"].(map[string]any)
				require.True(t, ok, "expected data field")
				require.NotNil(t, data["content"])
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockTextGenerationService(t)
			tt.setupService(mockService)

			handler := api.NewTextGenHandler(mockService, nil, nil)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/text/translate", bytes.NewReader(tt.requestBody))
			req.Header.Set("Content-Type", "application/json")

			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"})
			req = req.WithContext(ctx)

			w := httptest.NewRecorder()
			handler.Translate(w, req)

			require.Equal(t, tt.expectedStatus, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			if tt.validateResp != nil {
				tt.validateResp(t, resp)
			}
		})
	}
}

func TestTextGenHandler_Translate_Unauthorized(t *testing.T) {
	mockService := apimocks.NewMockTextGenerationService(t)

	handler := api.NewTextGenHandler(mockService, nil, nil)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/text/translate", bytes.NewReader(buildTranslateBody(validTipTapContentJSON(), "en", "fr")))
	req.Header.Set("Content-Type", "application/json")

	w := httptest.NewRecorder()
	handler.Translate(w, req)

	require.Equal(t, http.StatusUnauthorized, w.Code)

	var resp map[string]any
	err := json.NewDecoder(w.Body).Decode(&resp)
	require.NoError(t, err)

	errField, ok := resp["error"].(map[string]any)
	require.True(t, ok)
	require.Equal(t, "unauthorized", errField["code"])
}

func TestNewTextGenHandler(t *testing.T) {
	mockService := apimocks.NewMockTextGenerationService(t)

	handler := api.NewTextGenHandler(mockService, nil, nil)
	require.NotNil(t, handler)
}

type stubTextGenRoles struct {
	publish map[string]bool
}

func (s stubTextGenRoles) CanPublish(name string) bool {
	return s.publish[name]
}

func TestTextGenHandler_Enhance_Forbidden(t *testing.T) {
	tests := []struct {
		name     string
		roles    []string
		expected int
	}{
		{
			name:     "commentator cannot enhance",
			roles:    []string{"Commentator"},
			expected: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockTextGenerationService(t)
			handler := api.NewTextGenHandler(
				mockService,
				nil,
				nil,
				api.WithRoleService(stubTextGenRoles{publish: map[string]bool{}}),
			)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/text/enhance", bytes.NewReader(buildEnhanceBody(validTipTapContentJSON())))
			req.Header.Set("Content-Type", "application/json")
			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "2", Username: "commentator", Roles: tt.roles})
			req = req.WithContext(ctx)

			w := httptest.NewRecorder()
			handler.Enhance(w, req)

			require.Equal(t, tt.expected, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)
			errField, ok := resp["error"].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "INSUFFICIENT_PERMISSIONS", errField["code"])
		})
	}
}

func TestTextGenHandler_Translate_Forbidden(t *testing.T) {
	tests := []struct {
		name     string
		roles    []string
		expected int
	}{
		{
			name:     "commentator cannot translate",
			roles:    []string{"Commentator"},
			expected: http.StatusForbidden,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockTextGenerationService(t)
			handler := api.NewTextGenHandler(
				mockService,
				nil,
				nil,
				api.WithRoleService(stubTextGenRoles{publish: map[string]bool{}}),
			)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/text/translate", bytes.NewReader(buildTranslateBody(validTipTapContentJSON(), "en", "fr")))
			req.Header.Set("Content-Type", "application/json")
			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "2", Username: "commentator", Roles: tt.roles})
			req = req.WithContext(ctx)

			w := httptest.NewRecorder()
			handler.Translate(w, req)

			require.Equal(t, tt.expected, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)
			errField, ok := resp["error"].(map[string]any)
			require.True(t, ok)
			require.Equal(t, "INSUFFICIENT_PERMISSIONS", errField["code"])
		})
	}
}

func TestTextGenHandler_PublishAllowed(t *testing.T) {
	tests := []struct {
		name     string
		roles    []string
		endpoint string
	}{
		{
			name:     "contributor can enhance",
			roles:    []string{"Contributor"},
			endpoint: "enhance",
		},
		{
			name:     "contributor can translate",
			roles:    []string{"Contributor"},
			endpoint: "translate",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockTextGenerationService(t)
			if tt.endpoint == "enhance" {
				mockService.EXPECT().EnhanceText(
					mock.Anything,
					validTipTapContentJSON(),
					"tiptap",
					"",
				).Return(textgendomain.NewEnhanceResult(validTipTapContentJSON(), "", ""), nil)
			} else {
				mockService.EXPECT().TranslateText(
					mock.Anything,
					validTipTapContentJSON(),
					"",
					"",
					"en",
					"fr",
					"tiptap",
				).Return(textgendomain.NewTranslateResult(validTipTapContentJSON(), "", ""), nil)
			}
			handler := api.NewTextGenHandler(
				mockService,
				nil,
				nil,
				api.WithRoleService(stubTextGenRoles{publish: map[string]bool{"Contributor": true, "Admin": true}}),
			)

			var req *http.Request
			if tt.endpoint == "enhance" {
				req = httptest.NewRequest(http.MethodPost, "/api/v1/text/enhance", bytes.NewReader(buildEnhanceBody(validTipTapContentJSON())))
			} else {
				req = httptest.NewRequest(http.MethodPost, "/api/v1/text/translate", bytes.NewReader(buildTranslateBody(validTipTapContentJSON(), "en", "fr")))
			}
			req.Header.Set("Content-Type", "application/json")
			ctx := kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "contributor", Roles: tt.roles})
			req = req.WithContext(ctx)

			w := httptest.NewRecorder()
			if tt.endpoint == "enhance" {
				handler.Enhance(w, req)
			} else {
				handler.Translate(w, req)
			}

			require.Equal(t, http.StatusOK, w.Code)
		})
	}
}
