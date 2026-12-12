package media_test

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/color"
	"image/png"
	"strings"
	"testing"

	"github.com/aristorinjuang/lesstruct/kernel"
	media "github.com/aristorinjuang/lesstruct/modules/media/domain"
	mediamocks "github.com/aristorinjuang/lesstruct/modules/media/domain/mocks"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

// stubImageGen is an in-memory ImageGenerationService double recording the
// last request and returning canned bytes or an injected error.
type stubImageGen struct {
	data      []byte
	err       error
	supports  bool
	gotPrompt string
	gotRefs   []media.ImageReference
	gotSize   media.GenerationSize
	calls     int
}

func (s *stubImageGen) GenerateImage(
	ctx context.Context,
	prompt string,
	references []media.ImageReference,
	size media.GenerationSize,
) ([]byte, error) {
	s.calls++
	s.gotPrompt = prompt
	s.gotRefs = references
	s.gotSize = size
	return s.data, s.err
}

func (s *stubImageGen) SupportsImageReferences() bool {
	return s.supports
}

func mustGenerationSize(
	t *testing.T,
	aspectRatio string,
	width int,
	height int,
	og bool,
) media.GenerationSize {
	t.Helper()
	size, err := media.NewGenerationSize(aspectRatio, width, height, og)
	require.NoError(t, err)
	return size
}

func makePNGBytes(t *testing.T, width, height int) []byte {
	t.Helper()

	img := image.NewRGBA(image.Rect(0, 0, width, height))
	c := color.RGBA{30, 120, 200, 255}
	for y := range height {
		for x := range width {
			img.Set(x, y, c)
		}
	}
	var buf bytes.Buffer
	require.NoError(t, png.Encode(&buf, img))
	return buf.Bytes()
}

func TestService_GenerateImage(t *testing.T) {
	principal := kernel.Principal{ID: "1", Username: "testuser"}

	newService := func(t *testing.T, gen *stubImageGen) (*media.Service, *mediamocks.MockRepository, *stubStorage) {
		t.Helper()
		repo := mediamocks.NewMockRepository(t)
		storage := newStubStorage()
		svc := media.NewService(repo, storage, nil, media.WithImageGeneration(gen))
		return svc, repo, storage
	}

	expectPersist := func(repo *mediamocks.MockRepository) {
		repo.EXPECT().FindByHash(mock.Anything, mock.Anything).Return((*media.Media)(nil), media.ErrMediaNotFound)
		repo.EXPECT().Create(mock.Anything, mock.Anything).Return(nil)
	}

	t.Run("error - not configured", func(t *testing.T) {
		svc := media.NewService(nil, nil, nil)
		_, err := svc.GenerateImage(context.Background(), media.GenerateImageRequest{Prompt: "A sunset"}, principal)
		require.Error(t, err)
		assert.ErrorIs(t, err, media.ErrImageGenerationNotConfigured)
		assert.False(t, svc.IsImageGenerationEnabled())
		assert.False(t, svc.SupportsImageReferences())
	})

	tests := []struct {
		name         string
		gen          *stubImageGen
		req          media.GenerateImageRequest
		setup        func(repo *mediamocks.MockRepository, storage *stubStorage)
		wantWidth    int
		wantHeight   int
		wantErrIs    error
		wantPrompt   string
		wantRefCount int
		wantOGName   bool
	}{
		{
			name: "success - default size keeps provider pixels",
			gen:  &stubImageGen{data: makePNGBytes(t, 800, 450), supports: true},
			req:  media.GenerateImageRequest{Prompt: "A sunset"},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  800,
			wantHeight: 450,
			wantPrompt: "A sunset",
		},
		{
			name: "success - og crops to exact 1200x630",
			gen:  &stubImageGen{data: makePNGBytes(t, 320, 180), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A sunset",
				Size:   media.GenerationSize{OG: true},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  media.OGImageWidth,
			wantHeight: media.OGImageHeight,
			wantPrompt: "A sunset " + media.OpenGraphPromptSuffix,
			wantOGName: true,
		},
		{
			name: "success - custom exact size",
			gen:  &stubImageGen{data: makePNGBytes(t, 800, 600), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A banner",
				Size:   media.GenerationSize{Width: 400, Height: 300},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  400,
			wantHeight: 300,
			wantPrompt: "A banner Design this image to fill a 400x300 frame exactly. Keep the key subject centered with generous margins on all sides, as the edges may be cropped.",
		},
		{
			name: "success - matching aspect preset passes through",
			gen:  &stubImageGen{data: makePNGBytes(t, 800, 450), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A wide shot",
				Size:   media.GenerationSize{AspectRatio: "16:9"},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  800,
			wantHeight: 450,
			wantPrompt: "A wide shot",
		},
		{
			name: "success - library reference media loaded",
			gen:  &stubImageGen{data: makePNGBytes(t, 200, 200), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "In this style",
				ReferenceMediaIDs: []int{7},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				storage.saved["ref.webp"] = makePNGBytes(t, 64, 64)
				repo.EXPECT().FindByID(mock.Anything, 7).Return(&media.Media{
					ID:       7,
					UserID:   1,
					FilePath: "ref.webp",
				}, nil)
				expectPersist(repo)
			},
			wantWidth:    200,
			wantHeight:   200,
			wantPrompt:   "In this style",
			wantRefCount: 1,
		},
		{
			name: "error - empty prompt",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req:  media.GenerateImageRequest{Prompt: "   "},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrInvalidPrompt,
		},
		{
			name: "error - invalid size",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A sunset",
				Size:   media.GenerationSize{AspectRatio: "16:9", OG: true},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrInvalidImageSize,
		},
		{
			name: "error - provider failure wraps generation error",
			gen:  &stubImageGen{err: errors.New("provider down"), supports: true},
			req:  media.GenerateImageRequest{Prompt: "A sunset"},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrImageGenerationFailed,
		},
		{
			name: "error - references not supported",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: false},
			req: media.GenerateImageRequest{
				Prompt:     "A sunset",
				References: []media.ImageReference{{Data: makePNGBytes(t, 8, 8), MimeType: "image/png"}},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrImageReferencesNotSupported,
		},
		{
			name: "error - too many references across files and ids",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				References:        []media.ImageReference{{Data: makePNGBytes(t, 8, 8), MimeType: "image/png"}},
				ReferenceMediaIDs: []int{1, 2, 3},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrTooManyImageReferences,
		},
		{
			name: "error - reference media owned by another user",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{9},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				repo.EXPECT().FindByID(mock.Anything, 9).Return(&media.Media{
					ID:       9,
					UserID:   99,
					FilePath: "other.webp",
				}, nil)
			},
			wantErrIs: media.ErrMediaNotFound,
		},
		{
			name: "success - og size resolved by handler round-trips",
			gen:  &stubImageGen{data: makePNGBytes(t, 320, 180), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A sunset",
				Size:   mustGenerationSize(t, "", 0, 0, true),
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  media.OGImageWidth,
			wantHeight: media.OGImageHeight,
			wantPrompt: "A sunset " + media.OpenGraphPromptSuffix,
			wantOGName: true,
		},
		{
			name: "success - mismatched ratio output is center-cropped",
			gen:  &stubImageGen{data: makePNGBytes(t, 800, 800), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A wide shot",
				Size:   media.GenerationSize{AspectRatio: "16:9"},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				expectPersist(repo)
			},
			wantWidth:  800,
			wantHeight: 450,
			wantPrompt: "A wide shot",
		},
		{
			name: "error - prompt too long",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req:  media.GenerateImageRequest{Prompt: strings.Repeat("a", 1001)},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrInvalidPrompt,
		},
		{
			name: "error - provider returns undecodable bytes for a ratio request",
			gen:  &stubImageGen{data: []byte("not an image"), supports: true},
			req: media.GenerateImageRequest{
				Prompt: "A wide shot",
				Size:   media.GenerationSize{AspectRatio: "16:9"},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrImageGenerationFailed,
		},
		{
			name: "error - reference id zero",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{0},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrMediaNotFound,
		},
		{
			name: "error - reference repo failure",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{5},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				repo.EXPECT().FindByID(mock.Anything, 5).Return(nil, errors.New("db down"))
			},
			wantErrIs: media.ErrDatabaseFailed,
		},
		{
			name: "error - reference media not found",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{404},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				repo.EXPECT().FindByID(mock.Anything, 404).Return(nil, media.ErrMediaNotFound)
			},
			wantErrIs: media.ErrMediaNotFound,
		},
		{
			name: "error - provider references-not-supported passthrough",
			gen:  &stubImageGen{err: media.ErrImageReferencesNotSupported, supports: true},
			req:  media.GenerateImageRequest{Prompt: "A sunset"},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
			},
			wantErrIs: media.ErrImageReferencesNotSupported,
		},
		{
			name: "error - reference storage open failure",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{5},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				storage.openErr = errors.New("disk gone")
				repo.EXPECT().FindByID(mock.Anything, 5).Return(&media.Media{
					ID:       5,
					UserID:   1,
					FilePath: "ref.webp",
				}, nil)
			},
			wantErrIs: media.ErrStorageFailed,
		},
		{
			name: "error - stored reference bytes are not a usable image",
			gen:  &stubImageGen{data: makePNGBytes(t, 10, 10), supports: true},
			req: media.GenerateImageRequest{
				Prompt:            "A sunset",
				ReferenceMediaIDs: []int{5},
			},
			setup: func(repo *mediamocks.MockRepository, storage *stubStorage) {
				storage.saved["ref.webp"] = []byte("not an image")
				repo.EXPECT().FindByID(mock.Anything, 5).Return(&media.Media{
					ID:       5,
					UserID:   1,
					FilePath: "ref.webp",
				}, nil)
			},
			wantErrIs: media.ErrInvalidFileContent,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			svc, repo, storage := newService(t, tt.gen)
			tt.setup(repo, storage)

			got, err := svc.GenerateImage(context.Background(), tt.req, principal)
			if tt.wantErrIs != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErrIs)
				if tt.wantPrompt != "" {
					assert.Equal(t, tt.wantPrompt, tt.gen.gotPrompt)
				}
				return
			}

			require.NoError(t, err)
			require.NotNil(t, got)
			assert.Equal(t, tt.wantWidth, got.Width)
			assert.Equal(t, tt.wantHeight, got.Height)
			assert.Equal(t, tt.wantPrompt, tt.gen.gotPrompt)
			assert.Len(t, tt.gen.gotRefs, tt.wantRefCount)
			if tt.wantOGName {
				assert.Contains(t, got.OriginalFilename, "ai-generated-og-")
			}
		})
	}
}

func TestService_GenerateImage_AdminMayReferenceForeignMedia(t *testing.T) {
	gen := &stubImageGen{data: makePNGBytes(t, 200, 200), supports: true}
	repo := mediamocks.NewMockRepository(t)
	storage := newStubStorage()
	storage.saved["other.webp"] = makePNGBytes(t, 64, 64)
	repo.EXPECT().FindByID(mock.Anything, 9).Return(&media.Media{
		ID:       9,
		UserID:   99,
		FilePath: "other.webp",
	}, nil)
	repo.EXPECT().FindByHash(mock.Anything, mock.Anything).Return((*media.Media)(nil), media.ErrMediaNotFound)
	repo.EXPECT().Create(mock.Anything, mock.Anything).Return(nil)

	svc := media.NewService(repo, storage, nil, media.WithImageGeneration(gen))
	admin := kernel.Principal{ID: "1", Username: "admin", Roles: []string{"Admin"}}

	got, err := svc.GenerateImage(context.Background(), media.GenerateImageRequest{
		Prompt:            "In this style",
		ReferenceMediaIDs: []int{9},
	}, admin)
	require.NoError(t, err)
	require.NotNil(t, got)
	assert.Len(t, gen.gotRefs, 1)
}

func TestService_GenerateImage_InvalidPrincipalID(t *testing.T) {
	gen := &stubImageGen{data: makePNGBytes(t, 200, 200), supports: true}
	repo := mediamocks.NewMockRepository(t)
	storage := newStubStorage()
	svc := media.NewService(repo, storage, nil, media.WithImageGeneration(gen))

	_, err := svc.GenerateImage(context.Background(), media.GenerateImageRequest{
		Prompt:            "In this style",
		ReferenceMediaIDs: []int{9},
	}, kernel.Principal{ID: "not-a-number", Username: "broken"})
	require.Error(t, err)
	assert.ErrorIs(t, err, kernel.ErrInvalidPrincipalID)
}
