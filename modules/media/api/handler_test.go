package api_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"image"
	"image/color"
	"image/png"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/kernel/httpx"
	mediaapi "github.com/aristorinjuang/lesstruct/modules/media/api"
	apimocks "github.com/aristorinjuang/lesstruct/modules/media/api/mocks"
	media "github.com/aristorinjuang/lesstruct/modules/media/domain"
	mediamocks "github.com/aristorinjuang/lesstruct/modules/media/domain/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
	ximagewebp "golang.org/x/image/webp"
)

// stubRoles is a test-only role registry granting the media capability to a
// fixed set of roles. It satisfies mediaapi.RoleCapabilities without the
// core role service, which the module cannot import.
type stubRoles struct {
	media map[string]bool
}

func (s *stubRoles) CanMedia(name string) bool {
	return s.media[name]
}

func createMultipartFormData(t *testing.T, fieldName, filename string, fileData []byte) (*bytes.Buffer, string) {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	part, err := writer.CreateFormFile(fieldName, filename)
	require.NoError(t, err)

	_, err = part.Write(fileData)
	require.NoError(t, err)

	err = writer.WriteField("alt_text", "Test image")
	require.NoError(t, err)

	err = writer.Close()
	require.NoError(t, err)

	return &buf, writer.FormDataContentType()
}

// generateTestFile is a single reference file in a multipart generate request.
type generateTestFile struct {
	filename string
	data     []byte
}

// createGenerateMultipartFormData builds a multipart generate request body with a
// prompt field, the given files under the "references" field, and any extra
// text fields.
func createGenerateMultipartFormData(
	t *testing.T,
	prompt string,
	files []generateTestFile,
	extraFields map[string]string,
) (*bytes.Buffer, string) {
	t.Helper()

	var buf bytes.Buffer
	writer := multipart.NewWriter(&buf)

	require.NoError(t, writer.WriteField("prompt", prompt))
	for name, value := range extraFields {
		require.NoError(t, writer.WriteField(name, value))
	}
	for _, f := range files {
		part, err := writer.CreateFormFile("references", f.filename)
		require.NoError(t, err)
		_, err = part.Write(f.data)
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())

	return &buf, writer.FormDataContentType()
}

// oversizePNGTestFile returns a reference file just over the size limit with a
// valid PNG header so the size check (not the content check) rejects it.
func oversizePNGTestFile() generateTestFile {
	data := make([]byte, media.MaxFileSize+1)
	copy(data, []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A})
	return generateTestFile{filename: "big.png", data: data}
}

// makeTestPNG builds valid PNG bytes of the given size for generate tests.
func makeTestPNG(t *testing.T, width, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{30, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

// isOGWebP reports whether data is a WebP image of exactly the Open Graph size.
func isOGWebP(data []byte) bool {
	if len(data) < 12 || string(data[0:4]) != "RIFF" || string(data[8:12]) != "WEBP" {
		return false
	}
	img, err := ximagewebp.Decode(bytes.NewReader(data))
	if err != nil {
		return false
	}
	return img.Bounds().Dx() == media.OGImageWidth && img.Bounds().Dy() == media.OGImageHeight
}

func TestMediaHandler_Upload_Duplicate(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "duplicate upload returns existing media",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			existingMedia := &media.Media{
				ID:               42,
				UserID:           1,
				Filename:         "abc123def4567890.webp",
				OriginalFilename: "sunset.jpg",
				URL:              "http://localhost:8080/uploads/media/abc123def4567890.webp",
				Hash:             "sha256hash",
			}

			dupErr := &media.DuplicateMediaError{Existing: existingMedia}

			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().Upload(
				mock.Anything,
				mock.AnythingOfType("media.UploadRequest"),
			).Return((*media.Media)(nil), dupErr)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
			body, contentType := createMultipartFormData(t, "image", "sunset.jpg", imgData)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
			req.Header.Set("Content-Type", contentType)

			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.Upload(w, req)

			require.Equal(t, http.StatusOK, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			data, ok := resp["data"].(map[string]any)
			require.True(t, ok, "expected data field in response")
			assert.Equal(t, true, data["duplicate"])

			existing, ok := data["existingMedia"].(map[string]any)
			require.True(t, ok, "expected existingMedia field in response")
			assert.Equal(t, float64(42), existing["id"])
			assert.Equal(t, "sunset.jpg", existing["originalFilename"])
		})
	}
}

func TestMediaHandler_Upload_Force(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "force upload returns created status",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			forceMedia := &media.Media{
				ID:               43,
				UserID:           1,
				Filename:         "abc123def4567890_1.webp",
				OriginalFilename: "sunset-2.jpg",
				URL:              "http://localhost:8080/uploads/media/abc123def4567890_1.webp",
				Hash:             "sha256hash_1",
			}

			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().ForceUpload(
				mock.Anything,
				mock.AnythingOfType("media.UploadRequest"),
			).Return(forceMedia, nil)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
			body, contentType := createMultipartFormData(t, "image", "sunset.jpg", imgData)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload?force=true", body)
			req.Header.Set("Content-Type", contentType)

			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.Upload(w, req)

			require.Equal(t, http.StatusCreated, w.Code)
		})
	}
}

func TestMediaHandler_Upload_ForceInvalidParam(t *testing.T) {
	tests := []struct {
		name string
	}{
		{
			name: "invalid force param falls back to normal upload",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			uploadedMedia := &media.Media{
				ID:               44,
				UserID:           1,
				Filename:         "abc123def4567890.webp",
				OriginalFilename: "photo.jpg",
				URL:              "http://localhost:8080/uploads/media/abc123def4567890.webp",
			}

			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().Upload(
				mock.Anything,
				mock.AnythingOfType("media.UploadRequest"),
			).Return(uploadedMedia, nil)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
			body, contentType := createMultipartFormData(t, "image", "photo.jpg", imgData)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload?force=yes", body)
			req.Header.Set("Content-Type", contentType)

			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.Upload(w, req)

			require.Equal(t, http.StatusCreated, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			data, ok := resp["data"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, "photo.jpg", data["originalFilename"])
		})
	}
}

func TestMediaHandler_Upload_OtherErrors(t *testing.T) {
	tests := []struct {
		name           string
		serviceError   error
		expectedStatus int
		expectedCode   string
	}{
		{
			name:           "invalid file",
			serviceError:   media.ErrInvalidFile,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_file",
		},
		{
			name:           "file too large",
			serviceError:   media.ErrFileTooLarge,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "file_too_large",
		},
		{
			name:           "invalid alt text",
			serviceError:   media.ErrInvalidAltText,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_alt_text",
		},
		{
			name:           "media not found",
			serviceError:   media.ErrMediaNotFound,
			expectedStatus: http.StatusNotFound,
			expectedCode:   "media_not_found",
		},
		{
			name:           "unauthorized",
			serviceError:   media.ErrUnauthorized,
			expectedStatus: http.StatusForbidden,
			expectedCode:   "forbidden",
		},
		{
			name:           "privacy scan failed",
			serviceError:   media.ErrPrivacyScanFailed,
			expectedStatus: http.StatusInternalServerError,
			expectedCode:   "privacy_scan_failed",
		},
		{
			name:           "internal error",
			serviceError:   errors.New("internal error"),
			expectedStatus: http.StatusInternalServerError,
			expectedCode:   "internal_error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().Upload(
				mock.Anything,
				mock.AnythingOfType("media.UploadRequest"),
			).Return((*media.Media)(nil), tt.serviceError)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
			body, contentType := createMultipartFormData(t, "image", "test.png", imgData)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
			req.Header.Set("Content-Type", contentType)

			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.Upload(w, req)

			require.Equal(t, tt.expectedStatus, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			errObj, ok := resp["error"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tt.expectedCode, errObj["code"])
		})
	}
}

func TestMediaHandler_GetMediaByID_Variants(t *testing.T) {
	tests := []struct {
		name     string
		variants map[string]media.MediaVariant
		wantErr  bool
	}{
		{
			name: "single variant",
			variants: map[string]media.MediaVariant{
				"_thumb": {
					FilePath: "data/uploads/media/abc123def456789a_thumb.webp",
					URL:      "http://localhost:8080/uploads/media/abc123def456789a_thumb.webp",
					Width:    370,
					Height:   247,
				},
			},
			wantErr: false,
		},
		{
			name: "multiple variants",
			variants: map[string]media.MediaVariant{
				"_thumb": {
					FilePath: "data/uploads/media/abc123def456789a_thumb.webp",
					URL:      "http://localhost:8080/uploads/media/abc123def456789a_thumb.webp",
					Width:    370,
					Height:   247,
				},
				"_medium": {
					FilePath: "data/uploads/media/abc123def456789a_medium.webp",
					URL:      "http://localhost:8080/uploads/media/abc123def456789a_medium.webp",
					Width:    768,
					Height:   512,
				},
			},
			wantErr: false,
		},
		{
			name:     "empty variants",
			variants: map[string]media.MediaVariant{},
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mediaItem := &media.Media{
				ID:               1,
				UserID:           1,
				Filename:         "abc123def456789a.webp",
				OriginalFilename: "sunset.jpg",
				MimeType:         media.MimeTypeWebP,
				FileSize:         50000,
				Width:            1920,
				Height:           1280,
				AltText:          "A beautiful sunset",
				IsWebP:           true,
				FilePath:         "data/uploads/media/abc123def456789a.webp",
				URL:              "http://localhost:8080/uploads/media/abc123def456789a.webp",
				Hash:             "abc123def456789a",
				Variants:         tt.variants,
				UploadedBy:       "Test User",
				CreatedAt:        time.Date(2026, 5, 27, 10, 0, 0, 0, time.UTC),
				UpdatedAt:        time.Date(2026, 5, 27, 10, 0, 0, 0, time.UTC),
			}

			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().GetByID(mock.Anything, 1).Return(mediaItem, nil)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			req := httptest.NewRequest(http.MethodGet, "/api/v1/media/1", nil)
			req.SetPathValue("id", "1")
			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.GetMediaByID(w, req)

			require.Equal(t, http.StatusOK, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			data, ok := resp["data"].(map[string]any)
			require.True(t, ok)

			variants, ok := data["variants"].(map[string]any)
			require.True(t, ok)

			if len(tt.variants) == 0 {
				assert.Empty(t, variants)
				return
			}

			for suffix, expected := range tt.variants {
				v, ok := variants[suffix].(map[string]any)
				require.True(t, ok, "expected variant %q in response", suffix)
				assert.Equal(t, expected.URL, v["url"])
				assert.Equal(t, float64(expected.Width), v["width"])
				assert.Equal(t, float64(expected.Height), v["height"])
			}
		})
	}
}

func TestMediaHandler_GetMedia(t *testing.T) {
	// Admin principal: the list scope expectations below pin the global scope.
	principal := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}

	makeMedia := func(id int) *media.Media {
		return &media.Media{
			ID:               id,
			UserID:           1,
			Filename:         "media" + strconv.Itoa(id) + ".webp",
			OriginalFilename: "image" + strconv.Itoa(id) + ".jpg",
			MimeType:         media.MimeTypeWebP,
			FileSize:         50000,
			Width:            1920,
			Height:           1280,
			AltText:          "Image " + strconv.Itoa(id),
			IsWebP:           true,
			FilePath:         "data/uploads/media/media" + strconv.Itoa(id) + ".webp",
			URL:              "http://localhost:8080/uploads/media/media" + strconv.Itoa(id) + ".webp",
			Hash:             "hash-" + strconv.Itoa(id),
			Variants:         map[string]media.MediaVariant{},
			UploadedBy:       "Test User",
			CreatedAt:        time.Date(2026, 5, 27, 10, 0, 0, 0, time.UTC),
			UpdatedAt:        time.Date(2026, 5, 27, 10, 0, 0, 0, time.UTC),
		}
	}

	tests := []struct {
		name           string
		target         string
		mockSearch     string
		mockDateFilter string
		mockLimit      int
		mockBeforeID   int
		mediaList      []*media.Media
		mockTotal      int
		wantTotal      int
		wantCount      int
		wantHasMore    bool
		wantNextCursor int
		wantCode       string
	}{
		{
			name:           "list with mixed variants returns bare array without pagination",
			target:         "/api/v1/media",
			mockSearch:     "",
			mockDateFilter: "",
			mockLimit:      51,
			mockBeforeID:   0,
			mediaList: func() []*media.Media {
				first := makeMedia(1)
				first.Filename = "abc123def456789a.webp"
				first.OriginalFilename = "sunset.jpg"
				first.Hash = "abc123def456789a"
				first.FilePath = "data/uploads/media/abc123def456789a.webp"
				first.URL = "http://localhost:8080/uploads/media/abc123def456789a.webp"
				first.Variants = map[string]media.MediaVariant{
					"_thumb": {
						FilePath: "data/uploads/media/abc123def456789a_thumb.webp",
						URL:      "http://localhost:8080/uploads/media/abc123def456789a_thumb.webp",
						Width:    370,
						Height:   247,
					},
				}
				return []*media.Media{first, makeMedia(2)}
			}(),
			wantHasMore: false,
		},
		{
			name:           "paginated list returns nextCursor and hasMore",
			target:         "/api/v1/media?limit=10&cursor=" + httpx.EncodeCursor(20),
			mockSearch:     "",
			mockDateFilter: "",
			mockLimit:      11,
			mockBeforeID:   20,
			mediaList: func() []*media.Media {
				items := make([]*media.Media, 0, 11)
				for id := 20; id >= 10; id-- {
					items = append(items, makeMedia(id))
				}
				return items
			}(),
			wantCount:      10,
			wantHasMore:    true,
			wantNextCursor: 11,
			mockTotal:      42,
			wantTotal:      42,
		},
		{
			name:           "search and date filter are forwarded",
			target:         "/api/v1/media?search=sunset&date_filter=today",
			mockSearch:     "sunset",
			mockDateFilter: "today",
			mockLimit:      51,
			mockBeforeID:   0,
			mediaList:      []*media.Media{},
			mockTotal:      3,
			wantTotal:      3,
			wantHasMore:    false,
		},
		{
			name:     "invalid cursor returns 400",
			target:   "/api/v1/media?cursor=not-a-cursor",
			wantCode: "invalid_cursor",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)
			if tt.wantCode == "" {
				mockService.EXPECT().SearchMediaByCursor(
					mock.Anything,
					principal,
					tt.mockSearch,
					tt.mockDateFilter,
					tt.mockLimit,
					tt.mockBeforeID,
				).Return(tt.mediaList, nil)
				mockService.EXPECT().Count(
					mock.Anything,
					principal,
					tt.mockSearch,
					tt.mockDateFilter,
				).Return(tt.mockTotal, nil)
			}

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			req := httptest.NewRequest(http.MethodGet, tt.target, nil)
			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), principal))

			w := httptest.NewRecorder()
			handler.GetMedia(w, req)

			if tt.wantCode != "" {
				require.Equal(t, http.StatusBadRequest, w.Code)

				var errResp map[string]any
				require.NoError(t, json.NewDecoder(w.Body).Decode(&errResp))
				errorInfo, ok := errResp["error"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, tt.wantCode, errorInfo["code"])
				return
			}

			require.Equal(t, http.StatusOK, w.Code)

			var resp map[string]any
			err := json.NewDecoder(w.Body).Decode(&resp)
			require.NoError(t, err)

			mediaArr, ok := resp["data"].([]any)
			require.True(t, ok, "data must be a bare JSON array")
			wantCount := tt.wantCount
			if wantCount == 0 {
				wantCount = len(tt.mediaList)
			}
			require.Len(t, mediaArr, wantCount)

			meta, ok := resp["meta"].(map[string]any)
			require.True(t, ok)
			pagination, ok := meta["pagination"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tt.wantHasMore, pagination["hasMore"], "hasMore")
			if tt.wantTotal > 0 {
				total, ok := pagination["total"].(float64)
				require.True(t, ok, "total must be present")
				assert.Equal(t, float64(tt.wantTotal), total, "total")
			}

			if tt.wantHasMore {
				nextCursor, ok := pagination["nextCursor"].(string)
				require.True(t, ok)
				nextID, err := httpx.DecodeCursor(nextCursor)
				require.NoError(t, err)
				assert.Equal(t, tt.wantNextCursor, nextID, "nextCursor id")
			}

			if len(tt.mediaList) == 0 {
				return
			}

			first, ok := mediaArr[0].(map[string]any)
			require.True(t, ok)

			variants1, ok := first["variants"].(map[string]any)
			require.True(t, ok)

			thumb, ok := variants1["_thumb"].(map[string]any)
			if tt.mediaList[0].OriginalFilename == "sunset.jpg" {
				require.True(t, ok)
				assert.Equal(t, "http://localhost:8080/uploads/media/abc123def456789a_thumb.webp", thumb["url"])
				assert.Equal(t, float64(370), thumb["width"])
				assert.Equal(t, float64(247), thumb["height"])
			}

			second, ok := mediaArr[1].(map[string]any)
			require.True(t, ok)

			variants2, ok := second["variants"].(map[string]any)
			require.True(t, ok)
			assert.Empty(t, variants2)
		})
	}
}

// TestMediaHandler_GetMedia_NonAdminScopePassedThrough proves the handler
// forwards the caller's principal untouched: the service decides the scope
// (admins see everything, other roles their own library), the handler only
// carries identity through.
func TestMediaHandler_GetMedia_NonAdminScopePassedThrough(t *testing.T) {
	buyer := kernel.Principal{ID: "7", Username: "buyer", Roles: []string{"Commentator"}}

	mockService := apimocks.NewMockMediaServiceInterface(t)
	mockService.EXPECT().SearchMediaByCursor(
		mock.Anything,
		buyer,
		"",
		"",
		51,
		0,
	).Return([]*media.Media{}, nil)
	mockService.EXPECT().Count(
		mock.Anything,
		buyer,
		"",
		"",
	).Return(0, nil)

	handler := mediaapi.NewMediaHandler(mockService, nil, nil)

	req := httptest.NewRequest(http.MethodGet, "/api/v1/media", nil)
	req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), buyer))

	w := httptest.NewRecorder()
	handler.GetMedia(w, req)

	require.Equal(t, http.StatusOK, w.Code)

	var resp map[string]any
	require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
	_, ok := resp["data"].([]any)
	require.True(t, ok, "data must be a bare JSON array")
}

func TestMediaHandler_GenerateImage(t *testing.T) {
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	jpegHeader := []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10}

	tests := []struct {
		name              string
		setupImageGen     bool
		isMultipart       bool
		requestBody       string
		prompt            string
		refFiles          []generateTestFile
		extraFields       map[string]string
		mockImageBytes    []byte
		mockGenerateError error
		mockSaveError     error
		expectGenerate    bool
		expectSave        bool
		expectRefsCheck   bool
		supportsRefs      bool
		wantRefCount      int
		wantPromptSuffix  bool
		wantOGSize        bool
		expectedStatus    int
		expectedCode      string
	}{
		{
			name:           "success - generates and saves image",
			setupImageGen:  true,
			requestBody:    `{"prompt":"A beautiful sunset"}`,
			expectGenerate: true,
			expectSave:     true,
			wantRefCount:   0,
			expectedStatus: http.StatusCreated,
		},
		{
			name:           "error - no image gen service configured",
			setupImageGen:  false,
			requestBody:    `{"prompt":"A beautiful sunset"}`,
			expectedStatus: http.StatusServiceUnavailable,
			expectedCode:   "not_configured",
		},
		{
			name:           "error - empty prompt",
			setupImageGen:  true,
			requestBody:    `{"prompt":""}`,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_prompt",
		},
		{
			name:           "error - missing prompt field",
			setupImageGen:  true,
			requestBody:    `{}`,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_prompt",
		},
		{
			name:           "error - invalid JSON",
			setupImageGen:  true,
			requestBody:    `not json`,
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_request",
		},
		{
			name:              "error - generation fails",
			setupImageGen:     true,
			requestBody:       `{"prompt":"fail"}`,
			mockGenerateError: errors.New("API error"),
			expectGenerate:    true,
			wantRefCount:      0,
			expectedStatus:    http.StatusInternalServerError,
			expectedCode:      "generation_failed",
		},
		{
			name:           "error - save fails",
			setupImageGen:  true,
			requestBody:    `{"prompt":"duplicate image"}`,
			mockSaveError:  &media.DuplicateMediaError{Existing: &media.Media{ID: 99}},
			expectGenerate: true,
			expectSave:     true,
			wantRefCount:   0,
			expectedStatus: http.StatusOK,
		},
		{
			name:          "success - multipart generates with reference images",
			setupImageGen: true,
			isMultipart:   true,
			prompt:        "A sunset in the style of the references",
			refFiles: []generateTestFile{
				{filename: "ref1.png", data: pngHeader},
				{filename: "ref2.jpg", data: jpegHeader},
			},
			expectGenerate:  true,
			expectSave:      true,
			expectRefsCheck: true,
			supportsRefs:    true,
			wantRefCount:    2,
			expectedStatus:  http.StatusCreated,
		},
		{
			name:           "success - multipart without references",
			setupImageGen:  true,
			isMultipart:    true,
			prompt:         "A mountain lake",
			expectGenerate: true,
			expectSave:     true,
			wantRefCount:   0,
			expectedStatus: http.StatusCreated,
		},
		{
			name:          "error - too many reference images",
			setupImageGen: true,
			isMultipart:   true,
			prompt:        "A sunset",
			refFiles: []generateTestFile{
				{filename: "ref1.png", data: pngHeader},
				{filename: "ref2.png", data: pngHeader},
				{filename: "ref3.png", data: pngHeader},
				{filename: "ref4.png", data: pngHeader},
			},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_references",
		},
		{
			name:           "error - reference image too large",
			setupImageGen:  true,
			isMultipart:    true,
			prompt:         "A sunset",
			refFiles:       []generateTestFile{oversizePNGTestFile()},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "file_too_large",
		},
		{
			name:          "error - invalid reference image content",
			setupImageGen: true,
			isMultipart:   true,
			prompt:        "A sunset",
			refFiles: []generateTestFile{
				{filename: "ref.txt", data: []byte("not an image")},
			},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_file",
		},
		{
			name:          "error - references not supported by model",
			setupImageGen: true,
			isMultipart:   true,
			prompt:        "A sunset",
			refFiles: []generateTestFile{
				{filename: "ref.png", data: pngHeader},
			},
			expectRefsCheck: true,
			supportsRefs:    false,
			expectedStatus:  http.StatusBadRequest,
			expectedCode:    "references_not_supported",
		},
		{
			name:          "error - multipart missing prompt",
			setupImageGen: true,
			isMultipart:   true,
			prompt:        "",
			refFiles: []generateTestFile{
				{filename: "ref.png", data: pngHeader},
			},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_prompt",
		},
		{
			name:             "success - JSON og flag crops to 1200x630",
			setupImageGen:    true,
			requestBody:      `{"prompt":"A sunset","og":true}`,
			mockImageBytes:   makeTestPNG(t, 800, 450),
			expectGenerate:   true,
			expectSave:       true,
			wantRefCount:     0,
			wantPromptSuffix: true,
			wantOGSize:       true,
			expectedStatus:   http.StatusCreated,
		},
		{
			name:             "success - multipart og flag crops to 1200x630",
			setupImageGen:    true,
			isMultipart:      true,
			prompt:           "A sunset",
			extraFields:      map[string]string{"og": "true"},
			mockImageBytes:   makeTestPNG(t, 600, 800),
			expectGenerate:   true,
			expectSave:       true,
			wantRefCount:     0,
			wantPromptSuffix: true,
			wantOGSize:       true,
			expectedStatus:   http.StatusCreated,
		},
		{
			name:           "error - invalid og value",
			setupImageGen:  true,
			isMultipart:    true,
			prompt:         "A sunset",
			extraFields:    map[string]string{"og": "maybe"},
			expectedStatus: http.StatusBadRequest,
			expectedCode:   "invalid_request",
		},
		{
			name:             "error - og crop fails on invalid image",
			setupImageGen:    true,
			requestBody:      `{"prompt":"A sunset","og":true}`,
			mockImageBytes:   []byte{0x89, 0x50, 0x4E, 0x47},
			expectGenerate:   true,
			wantRefCount:     0,
			wantPromptSuffix: true,
			expectedStatus:   http.StatusInternalServerError,
			expectedCode:     "generation_failed",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)

			var imageGenService media.ImageGenerationService
			if tt.setupImageGen {
				mockImageGen := mediamocks.NewMockImageGenerationService(t)
				if tt.expectRefsCheck {
					mockImageGen.EXPECT().SupportsImageReferences().Return(tt.supportsRefs)
				}
				if tt.expectGenerate {
					var promptMatcher any = mock.Anything
					if tt.wantPromptSuffix {
						promptMatcher = mock.MatchedBy(func(prompt string) bool {
							return strings.Contains(prompt, media.OpenGraphPromptSuffix)
						})
					}
					mockImageBytes := tt.mockImageBytes
					if mockImageBytes == nil {
						mockImageBytes = []byte{0x89, 0x50, 0x4E, 0x47}
					}
					mockImageGen.EXPECT().GenerateImage(
						mock.Anything,
						promptMatcher,
						mock.MatchedBy(func(refs []media.ImageReference) bool {
							return len(refs) == tt.wantRefCount
						}),
					).Return(mockImageBytes, tt.mockGenerateError)
					if tt.expectSave {
						var saveMatcher any = mock.Anything
						if tt.wantOGSize {
							saveMatcher = mock.MatchedBy(func(data []byte) bool {
								return isOGWebP(data)
							})
						}
						mockService.EXPECT().GenerateFromBytes(
							mock.Anything,
							saveMatcher,
							mock.Anything,
							mock.Anything,
							mock.Anything,
						).Return(&media.Media{
							ID:               100,
							OriginalFilename: "ai-generated-20260605-120000.webp",
							URL:              "http://localhost:8080/uploads/media/abc123.webp",
							AltText:          "A beautiful sunset",
						}, tt.mockSaveError)
					}
				}
				imageGenService = mockImageGen
			}

			handler := mediaapi.NewMediaHandler(mockService, imageGenService, nil)

			var body *bytes.Buffer
			contentType := "application/json"
			if tt.isMultipart {
				body, contentType = createGenerateMultipartFormData(t, tt.prompt, tt.refFiles, tt.extraFields)
			} else {
				body = bytes.NewBufferString(tt.requestBody)
			}
			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/generate", body)
			req.Header.Set("Content-Type", contentType)
			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.GenerateImage(w, req)

			require.Equal(t, tt.expectedStatus, w.Code)

			if tt.expectedCode != "" && tt.expectedCode != "duplicate_media" {
				var resp map[string]any
				err := json.NewDecoder(w.Body).Decode(&resp)
				require.NoError(t, err)
				errObj, ok := resp["error"].(map[string]any)
				require.True(t, ok)
				assert.Equal(t, tt.expectedCode, errObj["code"])
			}
		})
	}
}

// TestMediaHandler_GenerateImage_ClampsAltText verifies the generate endpoint
// saves an over-long generation prompt as clamped alt text instead of failing
// the domain's 500-rune alt-text validation. The OG composition suffix must
// never leak into alt text either.
func TestMediaHandler_GenerateImage_ClampsAltText(t *testing.T) {
	longPrompt := strings.Repeat("a vivid landscape with mountains ", 20)

	tests := []struct {
		name string
		og   bool
	}{
		{
			name: "long prompt saved as clamped alt text",
			og:   false,
		},
		{
			name: "og suffix excluded from alt text",
			og:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockImageGen := mediamocks.NewMockImageGenerationService(t)
			mockImageGen.EXPECT().GenerateImage(
				mock.Anything,
				mock.Anything,
				mock.Anything,
			).Return(makeTestPNG(t, 800, 600), nil)

			var gotAltText string
			mockService.EXPECT().GenerateFromBytes(
				mock.Anything,
				mock.Anything,
				mock.Anything,
				mock.MatchedBy(func(alt string) bool {
					gotAltText = alt
					return true
				}),
				mock.Anything,
			).Return(&media.Media{ID: 100}, nil)

			handler := mediaapi.NewMediaHandler(mockService, mockImageGen, nil)

			requestBody := `{"prompt":"` + longPrompt + `"}`
			if tt.og {
				requestBody = `{"prompt":"` + longPrompt + `","og":true}`
			}
			body := bytes.NewBufferString(requestBody)
			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/generate", body)
			req.Header.Set("Content-Type", "application/json")
			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.GenerateImage(w, req)

			require.Equal(t, http.StatusCreated, w.Code)
			require.NotEmpty(t, gotAltText)
			assert.LessOrEqual(t, len([]rune(gotAltText)), media.MaxAltTextLength)
			assert.True(t, strings.HasPrefix(longPrompt, gotAltText), "alt text should be a prompt prefix")
			assert.NotContains(t, gotAltText, media.OpenGraphPromptSuffix)
		})
	}
}

// TestMediaHandler_RoleGate verifies media endpoints are gated by the caller's
// role capability when a role service is configured. A role without the media
// capability gets 403 on Upload, DeleteMedia, and GenerateImage; without a role
// service every authenticated user may (legacy behavior, covered by the
// existing tests).
func TestMediaHandler_RoleGate(t *testing.T) {
	roleService := &stubRoles{media: map[string]bool{}}

	roleServiceWithMedia := &stubRoles{media: map[string]bool{"Editor": true}}

	tests := []struct {
		name           string
		endpoint       func(*testing.T, *mediaapi.MediaHandler) int
		withRoleSvc    bool
		roleSvc        *stubRoles
		role           string
		expectedStatus int
	}{
		{
			name: "upload - role cannot manage media",
			endpoint: func(t *testing.T, h *mediaapi.MediaHandler) int {
				imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
				body, contentType := createMultipartFormData(t, "image", "sunset.jpg", imgData)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
				req.Header.Set("Content-Type", contentType)
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser", Roles: []string{"Editor"}}))
				w := httptest.NewRecorder()
				h.Upload(w, req)
				return w.Code
			},
			withRoleSvc:    true,
			roleSvc:        roleService,
			role:           "Editor",
			expectedStatus: http.StatusForbidden,
		},
		{
			name: "upload - role can manage media",
			endpoint: func(t *testing.T, h *mediaapi.MediaHandler) int {
				imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
				body, contentType := createMultipartFormData(t, "image", "sunset.jpg", imgData)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
				req.Header.Set("Content-Type", contentType)
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser", Roles: []string{"Editor"}}))
				w := httptest.NewRecorder()
				h.Upload(w, req)
				return w.Code
			},
			withRoleSvc:    true,
			roleSvc:        roleServiceWithMedia,
			role:           "Editor",
			expectedStatus: http.StatusCreated,
		},
		{
			name: "generate - role cannot manage media",
			endpoint: func(t *testing.T, h *mediaapi.MediaHandler) int {
				req := httptest.NewRequest(http.MethodPost, "/api/v1/media/generate", bytes.NewBufferString(`{"prompt":"a sunset"}`))
				req.Header.Set("Content-Type", "application/json")
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser", Roles: []string{"Editor"}}))
				w := httptest.NewRecorder()
				h.GenerateImage(w, req)
				return w.Code
			},
			withRoleSvc:    true,
			roleSvc:        roleService,
			role:           "Editor",
			expectedStatus: http.StatusForbidden,
		},
		{
			name: "delete - role cannot manage media",
			endpoint: func(t *testing.T, h *mediaapi.MediaHandler) int {
				req := httptest.NewRequest(http.MethodDelete, "/api/v1/media/1", nil)
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser", Roles: []string{"Editor"}}))
				w := httptest.NewRecorder()
				h.DeleteMedia(w, req)
				return w.Code
			},
			withRoleSvc:    true,
			roleSvc:        roleService,
			role:           "Editor",
			expectedStatus: http.StatusForbidden,
		},
		{
			name: "upload - no role service allows legacy",
			endpoint: func(t *testing.T, h *mediaapi.MediaHandler) int {
				imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
				body, contentType := createMultipartFormData(t, "image", "sunset.jpg", imgData)
				req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
				req.Header.Set("Content-Type", contentType)
				req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))
				w := httptest.NewRecorder()
				h.Upload(w, req)
				return w.Code
			},
			withRoleSvc:    false,
			expectedStatus: http.StatusCreated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)
			if tt.expectedStatus == http.StatusCreated {
				if tt.name == "upload - role can manage media" || tt.name == "upload - no role service allows legacy" {
					mockService.EXPECT().Upload(
						mock.Anything,
						mock.AnythingOfType("media.UploadRequest"),
					).Return(&media.Media{
						ID:               1,
						UserID:           1,
						Filename:         "abc.webp",
						OriginalFilename: "sunset.jpg",
						URL:              "http://localhost:8080/uploads/media/abc.webp",
						Hash:             "sha256hash",
					}, nil)
				}
			}

			var opts []mediaapi.MediaHandlerOption
			if tt.withRoleSvc {
				opts = append(opts, mediaapi.WithMediaRoleService(tt.roleSvc))
			}
			handler := mediaapi.NewMediaHandler(mockService, nil, nil, opts...)

			status := tt.endpoint(t, handler)
			require.Equal(t, tt.expectedStatus, status)
		})
	}
}

func TestMediaHandler_Upload_FailureCategories(t *testing.T) {
	tests := []struct {
		name             string
		serviceError     error
		expectedStatus   int
		expectedCode     string
		expectedCategory string
	}{
		{
			name:             "storage failure maps to storage_error with category",
			serviceError:     media.ErrStorageFailed,
			expectedStatus:   http.StatusInternalServerError,
			expectedCode:     "storage_error",
			expectedCategory: "storage",
		},
		{
			name:             "database failure maps to database_error with category",
			serviceError:     media.ErrDatabaseFailed,
			expectedStatus:   http.StatusInternalServerError,
			expectedCode:     "database_error",
			expectedCategory: "database",
		},
		{
			name:             "processing failure maps to processing_error with category",
			serviceError:     media.ErrProcessingFailed,
			expectedStatus:   http.StatusInternalServerError,
			expectedCode:     "processing_error",
			expectedCategory: "processing",
		},
		{
			name:             "wrapped database failure still maps by errors.Is",
			serviceError:     errors.Join(media.ErrDatabaseFailed, errors.New("insert failed")),
			expectedStatus:   http.StatusInternalServerError,
			expectedCode:     "database_error",
			expectedCategory: "database",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mockService := apimocks.NewMockMediaServiceInterface(t)
			mockService.EXPECT().Upload(
				mock.Anything,
				mock.AnythingOfType("media.UploadRequest"),
			).Return((*media.Media)(nil), tt.serviceError)

			handler := mediaapi.NewMediaHandler(mockService, nil, nil)

			imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
			body, contentType := createMultipartFormData(t, "image", "test.png", imgData)

			req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
			req.Header.Set("Content-Type", contentType)
			req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

			w := httptest.NewRecorder()
			handler.Upload(w, req)

			require.Equal(t, tt.expectedStatus, w.Code)

			var resp map[string]any
			require.NoError(t, json.NewDecoder(w.Body).Decode(&resp))
			errObj, ok := resp["error"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tt.expectedCode, errObj["code"])
			details, ok := errObj["details"].(map[string]any)
			require.True(t, ok, "expected details object")
			assert.Equal(t, tt.expectedCategory, details["category"])
		})
	}
}

func TestMediaHandler_Upload_LogsServerErrors(t *testing.T) {
	oldStderr := os.Stderr
	r, w, err := os.Pipe()
	require.NoError(t, err)
	os.Stderr = w
	defer func() { os.Stderr = oldStderr }()

	mockService := apimocks.NewMockMediaServiceInterface(t)
	mockService.EXPECT().Upload(
		mock.Anything,
		mock.AnythingOfType("media.UploadRequest"),
	).Return((*media.Media)(nil), errors.New("disk full"))

	handler := mediaapi.NewMediaHandler(mockService, nil, nil)

	imgData := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}
	body, contentType := createMultipartFormData(t, "image", "test.png", imgData)

	req := httptest.NewRequest(http.MethodPost, "/api/v1/media/upload", body)
	req.Header.Set("Content-Type", contentType)
	req = req.WithContext(kernel.ContextWithPrincipal(req.Context(), kernel.Principal{ID: "1", Username: "testuser"}))

	rec := httptest.NewRecorder()
	handler.Upload(rec, req)

	require.Equal(t, http.StatusInternalServerError, rec.Code)
	require.NoError(t, w.Close())
	out, err := io.ReadAll(r)
	require.NoError(t, err)
	assert.Contains(t, string(out), "media handler error")
	assert.Contains(t, string(out), "disk full")
}
