package infrastructure_test

import (
	"bytes"
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"net/http"
	"net/http/httptest"
	"strconv"
	"strings"
	"testing"

	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
	mediainfra "github.com/aristorinjuang/lesstruct/modules/media/infrastructure"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestImageGenerationService_SupportsImageReferences(t *testing.T) {
	tests := []struct {
		name      string
		service   mediadomain.ImageGenerationService
		supported bool
	}{
		{
			name:      "gemini supports reference images",
			service:   mediainfra.NewGoogleGeminiService("key", "gemini-2.5-flash-image", "", ""),
			supported: true,
		},
		{
			name:      "gpt image supports reference images",
			service:   mediainfra.NewGPTImageService("key", "", "gpt-image-2.6-flare", ""),
			supported: true,
		},
		{
			name:      "muse image supports reference images",
			service:   mediainfra.NewGPTImageService("key", "https://api.meta.ai/v1", "muse-image-1.0", ""),
			supported: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.supported, tt.service.SupportsImageReferences())
		})
	}
}

func TestGPTImageService_GenerateImageWithReferences_PartNaming(t *testing.T) {
	pngData := encodeTestImage(t, "png", 8, 6)
	jpegData := encodeTestImage(t, "jpeg", 6, 8)

	var (
		gotPrompt       string
		gotFieldNames   []string
		gotFilenames    []string
		gotContentTypes []string
	)
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/edits" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		if err := r.ParseMultipartForm(32 << 20); err != nil {
			http.Error(w, "cannot parse multipart form", http.StatusBadRequest)
			return
		}
		gotPrompt = r.FormValue("prompt")
		for fieldName, headers := range r.MultipartForm.File {
			for _, h := range headers {
				gotFieldNames = append(gotFieldNames, fieldName)
				gotFilenames = append(gotFilenames, h.Filename)
				gotContentTypes = append(gotContentTypes, h.Header.Get("Content-Type"))
			}
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"created":1,"data":[{"b64_json":"%s"}]}`, base64.StdEncoding.EncodeToString(pngData))
	}))
	defer server.Close()

	tests := []struct {
		name       string
		baseURL    string
		wantFields []string
	}{
		{
			name:       "openai keeps the SDK image array naming",
			baseURL:    "",
			wantFields: []string{"image[]", "image[]"},
		},
		{
			name:       "compatible providers get indexed part names",
			baseURL:    server.URL,
			wantFields: []string{"image[0]", "image[1]"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotPrompt = ""
			gotFieldNames = nil
			gotFilenames = nil
			gotContentTypes = nil
			if tt.baseURL == "" {
				t.Setenv("OPENAI_BASE_URL", server.URL)
			}
			service := mediainfra.NewGPTImageService("test-key", tt.baseURL, "gpt-image-2.6-flare", "")
			out, err := service.GenerateImage(context.Background(), "a sunset", []mediadomain.ImageReference{
				{Data: pngData, MimeType: "image/png"},
				{Data: jpegData, MimeType: "image/jpeg"},
			}, mediadomain.GenerationSize{})
			require.NoError(t, err)
			assert.Equal(t, pngData, out)
			assert.Equal(t, "a sunset", gotPrompt)
			assert.ElementsMatch(t, tt.wantFields, gotFieldNames)
			assert.ElementsMatch(t, []string{"reference-1.png", "reference-2.jpg"}, gotFilenames)
			assert.ElementsMatch(t, []string{"image/png", "image/jpeg"}, gotContentTypes)
		})
	}
}

func TestGPTImageService_SizeMapping(t *testing.T) {
	pngData := encodeTestImage(t, "png", 8, 6)

	var gotSize string
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/images/generations" {
			http.Error(w, "unexpected path", http.StatusNotFound)
			return
		}
		var body map[string]any
		require.NoError(t, json.NewDecoder(r.Body).Decode(&body))
		gotSize, _ = body["size"].(string)
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"created":1,"data":[{"b64_json":"%s"}]}`, base64.StdEncoding.EncodeToString(pngData))
	}))
	defer server.Close()

	parseSize := func(t *testing.T, raw string) (int, int) {
		t.Helper()
		widthText, heightText, found := strings.Cut(raw, "x")
		require.True(t, found, "size %q must look like WxH", raw)
		width, err := strconv.Atoi(widthText)
		require.NoError(t, err)
		height, err := strconv.Atoi(heightText)
		require.NoError(t, err)
		return width, height
	}

	tests := []struct {
		name     string
		size     mediadomain.GenerationSize
		wantSize string
	}{
		{
			name:     "no size requested sends no size",
			size:     mediadomain.GenerationSize{},
			wantSize: "",
		},
		{
			name:     "square preset",
			size:     mediadomain.GenerationSize{AspectRatio: "1:1"},
			wantSize: "1024x1024",
		},
		{
			name:     "landscape preset",
			size:     mediadomain.GenerationSize{AspectRatio: "16:9"},
			wantSize: "1536x864",
		},
		{
			name:     "social portrait preset",
			size:     mediadomain.GenerationSize{AspectRatio: "4:5"},
			wantSize: "1024x1280",
		},
		{
			name:     "story preset",
			size:     mediadomain.GenerationSize{AspectRatio: "9:16"},
			wantSize: "864x1536",
		},
		{
			name:     "open graph preset",
			size:     mediadomain.GenerationSize{OG: true},
			wantSize: "1216x640",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			gotSize = ""
			service := mediainfra.NewGPTImageService("test-key", server.URL, "gpt-image-2.6-flare", "")
			_, err := service.GenerateImage(context.Background(), "a sunset", nil, tt.size)
			require.NoError(t, err)
			assert.Equal(t, tt.wantSize, gotSize)
		})
	}

	t.Run("small custom sizes scale into the accepted pixel window", func(t *testing.T) {
		customs := []mediadomain.GenerationSize{
			{Width: 800, Height: 600},
			{Width: 800, Height: 400},
			{Width: 256, Height: 256},
			{Width: 890, Height: 297},
		}
		for _, custom := range customs {
			gotSize = ""
			service := mediainfra.NewGPTImageService("test-key", server.URL, "gpt-image-2.6-flare", "")
			_, err := service.GenerateImage(context.Background(), "a sunset", nil, custom)
			require.NoError(t, err)

			width, height := parseSize(t, gotSize)
			assert.Zero(t, width%16, "width %d must be a multiple of 16", width)
			assert.Zero(t, height%16, "height %d must be a multiple of 16", height)
			assert.GreaterOrEqual(t, width*height, 655360, "size %q below GPT Image minimum pixels", gotSize)
			assert.LessOrEqual(t, width*height, 8294400, "size %q above GPT Image maximum pixels", gotSize)
			ratio := float64(width) / float64(height)
			assert.LessOrEqual(t, ratio, 3.0, "size %q ratio above 3:1", gotSize)
			assert.GreaterOrEqual(t, ratio, 1.0/3.0, "size %q ratio below 1:3", gotSize)
		}
	})
}

// encodeTestImage builds small valid image bytes in the given format.
func encodeTestImage(t *testing.T, format string, width, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{30, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	var err error
	if format == "jpeg" {
		err = jpeg.Encode(&buf, img, nil)
	} else {
		err = png.Encode(&buf, img)
	}
	require.NoError(t, err)
	return buf.Bytes()
}
