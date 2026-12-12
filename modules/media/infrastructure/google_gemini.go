package infrastructure

import (
	"context"
	"fmt"
	"sync"

	"google.golang.org/genai"

	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
)

// geminiAspectRatios lists the aspect ratios Nano Banana (Gemini image)
// models steer to natively. It is the cross-version intersection: 2.5
// Flash Image through Nano Banana 3 all accept these values.
var geminiAspectRatios = []string{
	"1:1",
	"3:2",
	"2:3",
	"4:3",
	"3:4",
	"5:4",
	"4:5",
	"16:9",
	"9:16",
	"21:9",
}

// buildGeminiContents builds the text prompt plus one inline image part per
// reference image, matching how genai.Text builds a prompt-only request.
func buildGeminiContents(prompt string, references []mediadomain.ImageReference) []*genai.Content {
	parts := make([]*genai.Part, 0, len(references)+1)
	parts = append(parts, genai.NewPartFromText(prompt))
	for _, ref := range references {
		parts = append(parts, genai.NewPartFromBytes(ref.Data, ref.MimeType))
	}
	return []*genai.Content{{Role: genai.RoleUser, Parts: parts}}
}

// buildGeminiConfig assembles one request's image config: the requested
// size maps to the closest native Nano Banana aspect ratio, and the
// operator-configured image-size tier (1K/2K/4K) rides along unchanged.
func buildGeminiConfig(size mediadomain.GenerationSize, imageSize string, defaultAspectRatio string) *genai.GenerateContentConfig {
	config := &genai.GenerateContentConfig{}
	imageConfig := &genai.ImageConfig{}
	if imageSize != "" {
		imageConfig.ImageSize = imageSize
	}
	if target := size.Ratio(); target > 0 {
		imageConfig.AspectRatio = closestAspectRatio(target, geminiAspectRatios)
	} else if defaultAspectRatio != "" {
		imageConfig.AspectRatio = defaultAspectRatio
	}
	if imageConfig.ImageSize != "" || imageConfig.AspectRatio != "" {
		config.ImageConfig = imageConfig
	}
	return config
}

// GoogleGeminiService implements mediadomain.ImageGenerationService using
// Google Gemini (Nano Banana) models.
type GoogleGeminiService struct {
	mu          sync.Mutex
	client      *genai.Client
	apiKey      string
	model       string
	size        string
	aspectRatio string
}

var _ mediadomain.ImageGenerationService = (*GoogleGeminiService)(nil)

// genaiClient lazily builds the singleton client under a mutex so
// concurrent generations share one client safely.
func (s *GoogleGeminiService) genaiClient() (*genai.Client, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.client == nil {
		// Background context: a canceled request must not poison the
		// singleton, and a failed init is retried on the next call.
		client, err := genai.NewClient(context.Background(), &genai.ClientConfig{
			APIKey: s.apiKey,
		})
		if err != nil {
			return nil, fmt.Errorf("failed to create genai client: %w", err)
		}
		s.client = client
	}
	return s.client, nil
}

// SupportsImageReferences reports whether the service accepts reference images.
// Gemini image models accept inline image parts alongside the prompt.
func (s *GoogleGeminiService) SupportsImageReferences() bool {
	return true
}

// GenerateImage generates a single image using Google Gemini.
func (s *GoogleGeminiService) GenerateImage(
	ctx context.Context,
	prompt string,
	references []mediadomain.ImageReference,
	size mediadomain.GenerationSize,
) ([]byte, error) {
	client, err := s.genaiClient()
	if err != nil {
		return nil, err
	}

	config := buildGeminiConfig(size, s.size, s.aspectRatio)

	result, err := client.Models.GenerateContent(ctx, s.model, buildGeminiContents(prompt, references), config)
	if err != nil {
		return nil, fmt.Errorf("failed to generate image: %w", err)
	}

	if result == nil || len(result.Candidates) == 0 || result.Candidates[0].Content == nil {
		return nil, fmt.Errorf("no content in response")
	}

	for _, part := range result.Candidates[0].Content.Parts {
		if part.InlineData != nil && len(part.InlineData.Data) > 0 {
			return part.InlineData.Data, nil
		}
	}

	return nil, fmt.Errorf("no image generated in response")
}

// NewGoogleGeminiService creates a new Google Gemini image generation service.
func NewGoogleGeminiService(apiKey, model, size, aspectRatio string) *GoogleGeminiService {
	return &GoogleGeminiService{
		apiKey:      apiKey,
		model:       model,
		size:        size,
		aspectRatio: aspectRatio,
	}
}
