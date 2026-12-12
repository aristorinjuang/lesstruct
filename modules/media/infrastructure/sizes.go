package infrastructure

import (
	"fmt"
	"math"
	"strconv"
	"strings"

	mediadomain "github.com/aristorinjuang/lesstruct/modules/media/domain"
)

// parseRatioValue parses a "W:H" aspect ratio into a positive float.
func parseRatioValue(raw string) (float64, bool) {
	widthText, heightText, found := strings.Cut(strings.TrimSpace(raw), ":")
	if !found {
		return 0, false
	}
	width, err := strconv.ParseFloat(strings.TrimSpace(widthText), 64)
	if err != nil || width <= 0 {
		return 0, false
	}
	height, err := strconv.ParseFloat(strings.TrimSpace(heightText), 64)
	if err != nil || height <= 0 {
		return 0, false
	}
	return width / height, true
}

// closestAspectRatio returns the candidate ratio nearest to target on a
// log scale, so portrait and landscape misses weigh symmetrically.
func closestAspectRatio(target float64, candidates []string) string {
	best := ""
	bestDistance := math.MaxFloat64
	for _, candidate := range candidates {
		ratio, ok := parseRatioValue(candidate)
		if !ok {
			continue
		}
		distance := math.Abs(math.Log(ratio) - math.Log(target))
		if distance < bestDistance {
			bestDistance = distance
			best = candidate
		}
	}
	return best
}

// canonicalSize is one entry of the size table shared by the OpenAI image
// API shapes: every dimension is a multiple of 16 and the total pixel
// count sits inside GPT Image 2's limits.
type canonicalSize struct {
	ratio float64
	size  string
}

var canonicalSizes = []canonicalSize{
	{ratio: 1.0, size: "1024x1024"},
	{ratio: 16.0 / 9.0, size: "1536x864"},
	{ratio: 4.0 / 3.0, size: "1280x960"},
	{ratio: 3.0 / 2.0, size: "1536x1024"},
	{ratio: 3.0 / 4.0, size: "960x1280"},
	{ratio: 4.0 / 5.0, size: "1024x1280"},
	{ratio: 9.0 / 16.0, size: "864x1536"},
	{ratio: 21.0 / 9.0, size: "1792x768"},
	{ratio: float64(mediadomain.OGImageWidth) / float64(mediadomain.OGImageHeight), size: "1216x640"},
}

const (
	// minGPTImagePixels and maxGPTImagePixels bound GPT Image 2's accepted
	// total pixel count (655,360 to 8,294,400).
	minGPTImagePixels = 655_360
	maxGPTImagePixels = 8_294_400
	// maxGPTImageEdge is GPT Image 2's largest accepted edge.
	maxGPTImageEdge = 3840
)

// canonicalGPTSize maps a generation size onto the closest native "WxH"
// the GPT Image and Muse Image APIs accept. Exact custom sizes are scaled
// into GPT Image 2's pixel-count window, snapped to multiples of 16 with
// the ratio clamped to 3:1, and cropped back to the exact requested
// pixels server-side. It returns "" when no size was requested, so the
// operator-configured default applies.
func canonicalGPTSize(size mediadomain.GenerationSize) string {
	if size.OG {
		return "1216x640"
	}
	if size.IsExact() {
		width, height := size.Width, size.Height
		if width*height < minGPTImagePixels {
			scale := math.Sqrt(float64(minGPTImagePixels)/float64(width*height)) * 1.05
			width = int(float64(width) * scale)
			height = int(float64(height) * scale)
		}
		width = clampGPTEdge(snapToMultipleOf16(width))
		height = clampGPTEdge(snapToMultipleOf16(height))
		if width > height*3 {
			width = height * 3
		}
		if height > width*3 {
			height = width * 3
		}
		for width*height < minGPTImagePixels {
			// Grow the shorter edge so the ratio never crosses 3:1.
			if width >= height {
				height += 16
			} else {
				width += 16
			}
		}
		for width*height > maxGPTImagePixels {
			if width >= height {
				width -= 16
			} else {
				height -= 16
			}
		}
		return fmt.Sprintf("%dx%d", width, height)
	}
	target := size.Ratio()
	if target <= 0 {
		return ""
	}
	best := ""
	bestDistance := math.MaxFloat64
	for _, candidate := range canonicalSizes {
		distance := math.Abs(math.Log(candidate.ratio) - math.Log(target))
		if distance < bestDistance {
			bestDistance = distance
			best = candidate.size
		}
	}
	return best
}

// clampGPTEdge caps one edge at GPT Image 2's maximum edge length.
func clampGPTEdge(value int) int {
	if value > maxGPTImageEdge {
		return maxGPTImageEdge
	}
	return value
}

// snapToMultipleOf16 rounds a pixel dimension to the nearest multiple of
// 16 (GPT Image 2's size constraint), floored at 16.
func snapToMultipleOf16(value int) int {
	snapped := ((value + 8) / 16) * 16
	if snapped < 16 {
		return 16
	}
	return snapped
}
