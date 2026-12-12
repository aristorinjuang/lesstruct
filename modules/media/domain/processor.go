package media

import (
	"bytes"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"

	"github.com/deepteams/webp"
	"golang.org/x/image/draw"
	ximagewebp "golang.org/x/image/webp"
)

const (
	// OGImageWidth and OGImageHeight are the exact dimensions of an Open Graph
	// social preview image (1200x630, ~1.91:1).
	OGImageWidth  = 1200
	OGImageHeight = 630
)

// readHeader reads up to n bytes from the reader, returning what was read. An
// io.EOF may be returned alongside a shorter buffer; callers treat the result
// as a prefix of the stream.
func readHeader(r io.Reader, n int) ([]byte, error) {
	buf := make([]byte, n)
	read, err := io.ReadFull(r, buf)
	if err == io.EOF || err == io.ErrUnexpectedEOF {
		err = nil
	}
	return buf[:read], err
}

// isWebP reports whether the header starts with the RIFF/WEBP magic.
func isWebP(head []byte) bool {
	return len(head) >= 12 &&
		string(head[0:4]) == "RIFF" &&
		string(head[8:12]) == "WEBP"
}

// maxDecodedPixels bounds decompression-bomb exposure: a small compressed
// upload can declare enormous pixel dimensions whose full RGBA decode
// allocates hundreds of megabytes. 60 MP covers every real camera photo.
const maxDecodedPixels = 60_000_000

// errImageDimensionsTooLarge rejects images whose declared pixel count
// exceeds maxDecodedPixels before the full decode allocates.
var errImageDimensionsTooLarge = errors.New("image dimensions exceed the supported maximum")

// decodeImage decodes any registered image format. WebP is decoded through
// golang.org/x/image/webp explicitly instead of image.Decode: deepteams/webp
// (used for encoding) also registers a "webp" decoder whose VP8X/ALPH path
// fails on real-world files, and image.Decode picks the winner by init order
// — never leave that to chance.
//
// Decompression-bomb defense: the header is probed via DecodeConfig (cheap)
// and the pixel count checked before the full decode allocates width×height
// memory. The probe consumes image bytes; readers implementing io.ReadSeeker
// (every real call site) are rewound, exotic readers get their remainder
// buffered.
func decodeImage(r io.Reader) (image.Image, error) {
	head, err := readHeader(r, 12)
	if err != nil {
		return nil, err
	}

	var stream io.Reader
	if rs, ok := r.(io.ReadSeeker); ok {
		if err := probePixelBudget(head, rs); err != nil {
			return nil, err
		}
		if _, err := rs.Seek(0, io.SeekStart); err != nil {
			return nil, fmt.Errorf("failed to rewind image after dimension probe: %w", err)
		}
		stream = rs
	} else {
		rest, rerr := io.ReadAll(r)
		if rerr != nil {
			return nil, rerr
		}
		if err := probePixelBudget(head, bytes.NewReader(rest)); err != nil {
			return nil, err
		}
		stream = bytes.NewReader(append(head, rest...))
	}
	if isWebP(head) {
		return ximagewebp.Decode(stream)
	}
	img, _, err := image.Decode(stream)
	return img, err
}

// probePixelBudget reads the image dimensions from head+remainder and
// rejects them when the decoded pixel count exceeds the budget. Config
// failures are swallowed — the subsequent full decode reports the actual
// format error.
func probePixelBudget(head []byte, r io.Reader) error {
	stream := io.MultiReader(bytes.NewReader(head), r)

	var cfg image.Config
	var err error
	if isWebP(head) {
		cfg, err = ximagewebp.DecodeConfig(stream)
	} else {
		cfg, _, err = image.DecodeConfig(stream)
	}
	if err != nil {
		return nil
	}
	return checkPixelBudget(cfg)
}

// checkPixelBudget rejects declared dimensions above maxDecodedPixels.
// Non-positive dimensions pass — the full decode reports the real error.
func checkPixelBudget(cfg image.Config) error {
	if cfg.Width <= 0 || cfg.Height <= 0 {
		return nil
	}
	if int64(cfg.Width)*int64(cfg.Height) > maxDecodedPixels {
		return fmt.Errorf("%w: %dx%d", errImageDimensionsTooLarge, cfg.Width, cfg.Height)
	}
	return nil
}

// decodeImageConfig decodes the dimensions/color model of an image without
// full decoding, using the same explicit WebP dispatch as decodeImage.
func decodeImageConfig(r io.Reader) (image.Config, error) {
	head, err := readHeader(r, 12)
	if err != nil {
		return image.Config{}, err
	}
	stream := io.MultiReader(bytes.NewReader(head), r)
	if isWebP(head) {
		return ximagewebp.DecodeConfig(stream)
	}
	config, _, err := image.DecodeConfig(stream)
	return config, err
}

// sanitizeWebP validates an already-sniffed WebP file and strips the metadata
// chunks (EXIF/XMP/ICC) that the previous decode-re-encode pipeline would
// have discarded — including GPS-bearing EXIF that would otherwise be served
// to every visitor. Files without metadata pass through byte-identical.
// Animated containers and frame-less (truncated) containers are rejected with
// clear errors instead of failing later at the thumbnail stage.
func sanitizeWebP(data []byte) ([]byte, error) {
	riffSize := int(binary.LittleEndian.Uint32(data[4:8]))
	dataEnd := 8 + riffSize
	if dataEnd > len(data) {
		return nil, errors.New("webp: RIFF size overruns the file")
	}

	var (
		out      []byte
		dropped  bool
		hasFrame bool
		hasAnim  bool
	)
	out = append(out, data[:12]...)
	offset := 12
	for offset < dataEnd {
		if offset+8 > dataEnd {
			return nil, errors.New("webp: truncated chunk header")
		}
		fcc := data[offset : offset+4]
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		payloadStart := offset + 8
		payloadEnd := payloadStart + size
		if payloadEnd > dataEnd {
			return nil, fmt.Errorf("webp: chunk %q size %d overruns the container", fcc, size)
		}
		paddedEnd := payloadEnd + (size % 2)
		if paddedEnd > dataEnd {
			return nil, fmt.Errorf("webp: chunk %q is missing its padding byte", fcc)
		}

		switch string(fcc) {
		case "VP8 ", "VP8L":
			hasFrame = true
		case "ANIM":
			hasAnim = true
		case "EXIF", "XMP ", "ICCP":
			dropped = true
			offset = paddedEnd
			continue
		}

		out = append(out, data[offset:paddedEnd]...)
		offset = paddedEnd
	}

	if hasAnim {
		return nil, errors.New("animated WebP is not supported")
	}
	if !hasFrame {
		return nil, errors.New("webp: no image frame (truncated or unsupported container)")
	}
	if !dropped {
		return data, nil
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out, nil
}

// aspectWithinTolerance reports whether two width/height ratios match
// within 2% — close enough that a center-crop would trim almost nothing,
// so the original bytes pass through untouched.
func aspectWithinTolerance(actual, target float64) bool {
	diff := actual - target
	if diff < 0 {
		diff = -diff
	}
	return diff/target <= 0.02
}

// cropToAspect center-crops img to the given width/height ratio.
func cropToAspect(img image.Image, ratio float64) image.Image {
	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	cropWidth := width
	cropHeight := height
	if float64(width)/float64(height) > ratio {
		cropWidth = int(math.Round(float64(height) * ratio))
	} else {
		cropHeight = int(math.Round(float64(width) / ratio))
	}
	if cropWidth == width && cropHeight == height {
		return img
	}

	x0 := bounds.Min.X + (width-cropWidth)/2
	y0 := bounds.Min.Y + (height-cropHeight)/2
	crop := image.Rect(x0, y0, x0+cropWidth, y0+cropHeight)

	cropped := image.NewRGBA(image.Rect(0, 0, cropWidth, cropHeight))
	draw.Draw(cropped, cropped.Bounds(), img, crop.Min, draw.Src)
	return cropped
}

// ProcessResult contains the result of image processing
type ProcessResult struct {
	WebpData []byte
	Metadata *ImageMetadata
	Hash     string
}

// Processor handles image processing operations
type Processor struct{}

// ConvertToWebP ensures the input is a WebP image: already-WebP input is
// passed through (metadata chunks stripped, still frames validated — no
// re-encode, no generation loss); every other registered format is decoded
// and re-encoded as WebP at Quality 80 / Method 4.
func (p *Processor) ConvertToWebP(reader io.Reader) ([]byte, *ImageMetadata, error) {
	head, err := readHeader(reader, 12)
	if err != nil {
		return nil, nil, err
	}

	if isWebP(head) {
		rest, err := io.ReadAll(reader)
		if err != nil {
			return nil, nil, err
		}
		data := append(head, rest...)
		clean, err := sanitizeWebP(data)
		if err != nil {
			return nil, nil, err
		}
		config, err := ximagewebp.DecodeConfig(bytes.NewReader(clean))
		if err != nil {
			return nil, nil, err
		}
		return clean, &ImageMetadata{
			Width:  config.Width,
			Height: config.Height,
		}, nil
	}

	// Decompression-bomb defense: probe dimensions via DecodeConfig before
	// the full decode allocates width×height memory. The probe consumes
	// reader bytes; rewind to replay them for the decode. Callers pass
	// io.ReadSeeker (multipart sections, byte buffers).
	if err := probePixelBudget(head, reader); err != nil {
		return nil, nil, err
	}
	if seeker, ok := reader.(io.Seeker); ok {
		if _, err := seeker.Seek(0, io.SeekStart); err != nil {
			return nil, nil, err
		}
	}

	img, _, err := image.Decode(reader)
	if err != nil {
		return nil, nil, err
	}

	bounds := img.Bounds()
	metadata := &ImageMetadata{
		Width:  bounds.Dx(),
		Height: bounds.Dy(),
	}

	var buf bytes.Buffer
	if err := webp.Encode(&buf, img, &webp.EncoderOptions{
		Quality: 80,
		Method:  4,
	}); err != nil {
		return nil, nil, fmt.Errorf("failed to encode WebP: %w", err)
	}

	return buf.Bytes(), metadata, nil
}

// GenerateHash generates a SHA-256 hash of the file content
func (p *Processor) GenerateHash(reader io.Reader) (string, error) {
	hash := sha256.New()

	buf := make([]byte, 32*1024)
	for {
		n, err := reader.Read(buf)
		if n > 0 {
			// hash.Write on sha256 never returns an error, so we skip checking it
			_, _ = hash.Write(buf[:n])
		}
		if err != nil {
			if err == io.EOF {
				break
			}
			return "", err
		}
	}

	return hex.EncodeToString(hash.Sum(nil)), nil
}

// ExtractMetadata extracts image metadata without full decoding
func (p *Processor) ExtractMetadata(reader io.Reader) (*ImageMetadata, error) {
	config, err := decodeImageConfig(reader)
	if err != nil {
		return nil, err
	}

	return &ImageMetadata{
		Width:  config.Width,
		Height: config.Height,
	}, nil
}

// Resize resizes an image to maxWidth (downscale only) and returns WebP bytes.
func (p *Processor) Resize(reader io.Reader, maxWidth int) ([]byte, *ImageMetadata, error) {
	img, err := decodeImage(reader)
	if err != nil {
		return nil, nil, err
	}

	bounds := img.Bounds()
	width := bounds.Dx()
	height := bounds.Dy()

	if width <= maxWidth {
		metadata := &ImageMetadata{
			Width:  width,
			Height: height,
		}

		var buf bytes.Buffer
		if err := webp.Encode(&buf, img, &webp.EncoderOptions{
			Quality: 80,
			Method:  4,
		}); err != nil {
			return nil, nil, fmt.Errorf("failed to encode resized WebP: %w", err)
		}

		return buf.Bytes(), metadata, nil
	}

	newHeight := (maxWidth * height) / width
	dst := image.NewRGBA(image.Rect(0, 0, maxWidth, newHeight))
	draw.BiLinear.Scale(dst, dst.Bounds(), img, img.Bounds(), draw.Over, nil)

	metadata := &ImageMetadata{
		Width:  maxWidth,
		Height: newHeight,
	}

	var buf bytes.Buffer
	if err := webp.Encode(&buf, dst, &webp.EncoderOptions{
		Quality: 80,
		Method:  4,
	}); err != nil {
		return nil, nil, fmt.Errorf("failed to encode resized WebP: %w", err)
	}

	return buf.Bytes(), metadata, nil
}

// CropToAspect center-crops image data to the target width/height ratio
// without resizing, returning WebP bytes. When the image already matches
// the ratio within tolerance and is already WebP, the input bytes are
// returned unchanged — no resample, no quality loss; other formats are
// re-encoded to WebP without cropping.
func (p *Processor) CropToAspect(data []byte, targetWidth, targetHeight int) ([]byte, error) {
	if targetWidth <= 0 || targetHeight <= 0 {
		return nil, fmt.Errorf("invalid target aspect ratio %dx%d", targetWidth, targetHeight)
	}
	return p.CropToRatio(data, float64(targetWidth)/float64(targetHeight))
}

// CropToRatio center-crops image data to a width/height ratio without
// resizing, returning WebP bytes. When the image already matches the ratio
// within tolerance and is already WebP, the input bytes are returned
// unchanged.
func (p *Processor) CropToRatio(data []byte, ratio float64) ([]byte, error) {
	if ratio <= 0 {
		return nil, fmt.Errorf("invalid target ratio %v", ratio)
	}

	config, err := decodeImageConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to read image dimensions for crop: %w", err)
	}
	withinTolerance := config.Width > 0 && config.Height > 0 &&
		aspectWithinTolerance(float64(config.Width)/float64(config.Height), ratio)
	if withinTolerance && isWebP(data) {
		return data, nil
	}

	img, err := decodeImage(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image for ratio crop: %w", err)
	}

	cropped := img
	if !withinTolerance {
		cropped = cropToAspect(img, ratio)
	}

	var buf bytes.Buffer
	if err := webp.Encode(&buf, cropped, &webp.EncoderOptions{
		Quality: 80,
		Method:  4,
	}); err != nil {
		return nil, fmt.Errorf("failed to encode cropped WebP: %w", err)
	}

	return buf.Bytes(), nil
}

// CropAndResize center-crops image data to the width/height ratio and
// resizes it to exactly width x height, returning WebP bytes. When the
// image already has exactly those pixels and is already WebP, the input
// bytes are returned unchanged — no resample, no quality loss; other
// formats are re-encoded to WebP without resizing.
func (p *Processor) CropAndResize(data []byte, width, height int) ([]byte, error) {
	if width <= 0 || height <= 0 {
		return nil, fmt.Errorf("invalid target size %dx%d", width, height)
	}

	config, err := decodeImageConfig(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to read image dimensions for resize: %w", err)
	}
	exact := config.Width == width && config.Height == height
	if exact && isWebP(data) {
		return data, nil
	}

	img, err := decodeImage(bytes.NewReader(data))
	if err != nil {
		return nil, fmt.Errorf("failed to decode image for crop and resize: %w", err)
	}

	out := img
	if !exact {
		cropped := cropToAspect(img, float64(width)/float64(height))
		dst := image.NewRGBA(image.Rect(0, 0, width, height))
		draw.CatmullRom.Scale(dst, dst.Bounds(), cropped, cropped.Bounds(), draw.Over, nil)
		out = dst
	}

	var buf bytes.Buffer
	if err := webp.Encode(&buf, out, &webp.EncoderOptions{
		Quality: 80,
		Method:  4,
	}); err != nil {
		return nil, fmt.Errorf("failed to encode resized WebP: %w", err)
	}

	return buf.Bytes(), nil
}

// CropToOpenGraph center-crops image data to the Open Graph aspect ratio and
// resizes it to exactly OGImageWidth x OGImageHeight, returning WebP bytes.
func (p *Processor) CropToOpenGraph(data []byte) ([]byte, error) {
	return p.CropAndResize(data, OGImageWidth, OGImageHeight)
}

// NewProcessor creates a new image processor
func NewProcessor() *Processor {
	return &Processor{}
}
