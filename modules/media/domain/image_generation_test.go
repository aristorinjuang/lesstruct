package media_test

import (
	"strings"
	"testing"
	"unicode/utf8"

	media "github.com/aristorinjuang/lesstruct/modules/media/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestNewImageReference(t *testing.T) {
	pngHeader := []byte{0x89, 0x50, 0x4E, 0x47, 0x0D, 0x0A, 0x1A, 0x0A}

	tests := []struct {
		name         string
		data         []byte
		wantMimeType string
		wantErr      bool
		expectErr    error
	}{
		{
			name:         "valid png",
			data:         pngHeader,
			wantMimeType: "image/png",
			wantErr:      false,
		},
		{
			name:         "valid jpeg",
			data:         []byte{0xFF, 0xD8, 0xFF, 0xE0, 0x00, 0x10},
			wantMimeType: "image/jpeg",
			wantErr:      false,
		},
		{
			name:         "valid webp",
			data:         []byte{0x52, 0x49, 0x46, 0x46, 0x00, 0x00, 0x00, 0x00, 0x57, 0x45, 0x42, 0x50},
			wantMimeType: "image/webp",
			wantErr:      false,
		},
		{
			name:      "error - empty data",
			data:      []byte{},
			wantErr:   true,
			expectErr: media.ErrInvalidFileContent,
		},
		{
			name:      "error - exceeds size limit",
			data:      append(pngHeader, make([]byte, media.MaxFileSize)...),
			wantErr:   true,
			expectErr: media.ErrFileTooLarge,
		},
		{
			name:      "error - unsupported content",
			data:      []byte("not an image"),
			wantErr:   true,
			expectErr: media.ErrInvalidFileContent,
		},
		{
			name:      "error - gif is not supported by reference-capable providers",
			data:      []byte("GIF89a"),
			wantErr:   true,
			expectErr: media.ErrInvalidFileContent,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ref, err := media.NewImageReference(tt.data)
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.expectErr)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantMimeType, ref.MimeType)
			assert.Equal(t, tt.data, ref.Data)
		})
	}
}

func TestBuildGenerationPrompt(t *testing.T) {
	tests := []struct {
		name     string
		prompt   string
		og       bool
		expected string
	}{
		{
			name:     "non-og prompt unchanged",
			prompt:   "A sunset over the ocean",
			og:       false,
			expected: "A sunset over the ocean",
		},
		{
			name:     "og prompt gains composition guidance",
			prompt:   "A sunset over the ocean",
			og:       true,
			expected: "A sunset over the ocean " + media.OpenGraphPromptSuffix,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, media.BuildGenerationPrompt(tt.prompt, tt.og))
		})
	}
}

func TestAltTextFromPrompt(t *testing.T) {
	tests := []struct {
		name     string
		prompt   string
		expected string
	}{
		{
			name:     "short prompt unchanged",
			prompt:   "A sunset over the ocean",
			expected: "A sunset over the ocean",
		},
		{
			name:     "surrounding whitespace trimmed",
			prompt:   "  A sunset over the ocean\n",
			expected: "A sunset over the ocean",
		},
		{
			name:     "exactly at the limit unchanged",
			prompt:   strings.Repeat("a", media.MaxAltTextLength),
			expected: strings.Repeat("a", media.MaxAltTextLength),
		},
		{
			name:     "over-long prompt cut at the word boundary",
			prompt:   strings.Repeat("word ", 120),
			expected: strings.Repeat("word ", 99) + "word",
		},
		{
			name:     "single over-long token hard-cut",
			prompt:   strings.Repeat("x", 600),
			expected: strings.Repeat("x", media.MaxAltTextLength),
		},
		{
			name:     "multibyte runes counted as runes",
			prompt:   strings.Repeat("☀", 600),
			expected: strings.Repeat("☀", media.MaxAltTextLength),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := media.AltTextFromPrompt(tt.prompt)
			assert.Equal(t, tt.expected, result)
			assert.LessOrEqual(t, utf8.RuneCountInString(result), media.MaxAltTextLength)
		})
	}
}

func TestNewGenerationSize(t *testing.T) {
	tests := []struct {
		name        string
		aspectRatio string
		width       int
		height      int
		og          bool
		wantRatio   float64
		wantExact   bool
		wantErr     bool
	}{
		{
			name:      "default is empty",
			wantRatio: 0,
		},
		{
			name:        "aspect preset",
			aspectRatio: "16:9",
			wantRatio:   16.0 / 9.0,
		},
		{
			name:        "aspect preset with spaces trimmed",
			aspectRatio: " 4:5 ",
			wantRatio:   4.0 / 5.0,
		},
		{
			name:      "og resolves to exact pixels",
			og:        true,
			wantRatio: float64(media.OGImageWidth) / float64(media.OGImageHeight),
			wantExact: true,
		},
		{
			name:      "custom exact pixels",
			width:     800,
			height:    400,
			wantRatio: 2,
			wantExact: true,
		},
		{
			name:        "error - two sizing modes",
			aspectRatio: "16:9",
			og:          true,
			wantErr:     true,
		},
		{
			name:    "error - custom without height",
			width:   800,
			wantErr: true,
		},
		{
			name:    "error - custom below minimum",
			width:   100,
			height:  400,
			wantErr: true,
		},
		{
			name:    "error - custom above maximum",
			width:   4096,
			height:  1024,
			wantErr: true,
		},
		{
			name:    "error - custom ratio too wide",
			width:   2048,
			height:  256,
			wantErr: true,
		},
		{
			name:        "error - malformed aspect ratio",
			aspectRatio: "wide",
			wantErr:     true,
		},
		{
			name:        "error - aspect ratio outside bounds",
			aspectRatio: "21:5",
			wantErr:     true,
		},
		{
			name:        "error - aspect ratio non-numeric height",
			aspectRatio: "16:x",
			wantErr:     true,
		},
		{
			name:        "error - aspect ratio zero part",
			aspectRatio: "0:9",
			wantErr:     true,
		},
		{
			name:        "error - aspect ratio oversized part",
			aspectRatio: "2000000:1",
			wantErr:     true,
		},
		{
			name:      "boundary - exact 3:1 custom allowed",
			width:     768,
			height:    256,
			wantRatio: 3,
			wantExact: true,
		},
		{
			name:        "boundary - exact 1:3 aspect allowed",
			aspectRatio: "1:3",
			wantRatio:   1.0 / 3.0,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			size, err := media.NewGenerationSize(tt.aspectRatio, tt.width, tt.height, tt.og)
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, media.ErrInvalidImageSize)
				return
			}
			require.NoError(t, err)
			assert.InDelta(t, tt.wantRatio, size.Ratio(), 0.0001)
			assert.Equal(t, tt.wantExact, size.IsExact())
			// A resolved size must re-validate cleanly (handlers resolve,
			// then the service resolves again).
			require.NoError(t, size.Validate())
			again, err := media.NewGenerationSize(size.AspectRatio, size.Width, size.Height, size.OG)
			require.NoError(t, err)
			assert.Equal(t, size, again)
		})
	}
}

func TestBuildGenerationPromptForSize(t *testing.T) {
	tests := []struct {
		name     string
		prompt   string
		size     media.GenerationSize
		expected string
	}{
		{
			name:     "aspect preset leaves prompt untouched",
			prompt:   "A sunset",
			size:     media.GenerationSize{AspectRatio: "16:9"},
			expected: "A sunset",
		},
		{
			name:     "og gains the Open Graph suffix",
			prompt:   "A sunset",
			size:     media.GenerationSize{OG: true, Width: media.OGImageWidth, Height: media.OGImageHeight},
			expected: "A sunset " + media.OpenGraphPromptSuffix,
		},
		{
			name:     "custom exact gains the frame hint",
			prompt:   "A sunset",
			size:     media.GenerationSize{Width: 800, Height: 400},
			expected: "A sunset Design this image to fill a 800x400 frame exactly. Keep the key subject centered with generous margins on all sides, as the edges may be cropped.",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, media.BuildGenerationPromptForSize(tt.prompt, tt.size))
		})
	}
}
