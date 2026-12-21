package media_test

import (
	"bytes"
	"compress/zlib"
	"encoding/binary"
	"errors"
	"hash/crc32"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"testing"

	media "github.com/aristorinjuang/lesstruct/modules/media/domain"
	"github.com/deepteams/webp"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	ximagewebp "golang.org/x/image/webp"
)

// insertWebPChunk rebuilds the RIFF container with an extra chunk inserted
// right after the header, fixing the RIFF size field. The chunk's payload is
// zero-padded to an even length per the RIFF spec.
func insertWebPChunk(t *testing.T, data []byte, fcc string, payload []byte) []byte {
	t.Helper()
	require.True(t, len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP")

	var out []byte
	out = append(out, data[:12]...)
	out = append(out, fcc...)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(len(payload)))
	out = append(out, size[:]...)
	out = append(out, payload...)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}
	out = append(out, data[12:]...)

	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// appendWebPChunk appends one chunk at the end of the RIFF container
// (after the frame chunks, where the WebP metadata rules put it),
// fixing the RIFF size field.
func appendWebPChunk(t *testing.T, data []byte, fcc string, payload []byte) []byte {
	t.Helper()
	require.True(t, len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP")

	out := append([]byte(nil), data...)
	out = append(out, fcc...)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(len(payload)))
	out = append(out, size[:]...)
	out = append(out, payload...)
	if len(payload)%2 == 1 {
		out = append(out, 0)
	}
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// insertPNGChunk inserts one chunk (with its CRC) just before IEND.
func insertPNGChunk(t *testing.T, data []byte, typ string, payload []byte) []byte {
	t.Helper()
	require.Equal(t, string(data[:8]), "\x89PNG\r\n\x1a\n")
	offset := 8
	for offset+8 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		if string(data[offset+4:offset+8]) == "IEND" {
			chunk := make([]byte, 0, 12+len(payload))
			var sizeBytes [4]byte
			binary.BigEndian.PutUint32(sizeBytes[:], uint32(len(payload)))
			chunk = append(chunk, sizeBytes[:]...)
			chunk = append(chunk, typ...)
			chunk = append(chunk, payload...)
			var crcBytes [4]byte
			binary.BigEndian.PutUint32(crcBytes[:], crc32.ChecksumIEEE(chunk[4:]))
			chunk = append(chunk, crcBytes[:]...)
			out := append([]byte(nil), data[:offset]...)
			out = append(out, chunk...)
			return append(out, data[offset:]...)
		}
		offset += 12 + size
	}
	t.Fatal("PNG has no IEND chunk")
	return nil
}

// insertJPEGAPP1 inserts one APP1 segment right after the SOI marker.
func insertJPEGAPP1(t *testing.T, data []byte, payload []byte) []byte {
	t.Helper()
	require.True(t, len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8)
	segment := []byte{0xFF, 0xE1, byte((len(payload) + 2) >> 8), byte(len(payload) + 2)}
	segment = append(segment, payload...)
	out := append([]byte(nil), data[:2]...)
	out = append(out, segment...)
	return append(out, data[2:]...)
}

// pngXMPBytes returns PNG bytes carrying xmp in an iTXt chunk.
func pngXMPBytes(t *testing.T, width, height int, xmp string) []byte {
	t.Helper()
	payload := append([]byte("XML:com.adobe.xmp"), 0, 0, 0, 0, 0)
	payload = append(payload, xmp...)
	return insertPNGChunk(t, testPNGBytes(t, width, height), "iTXt", payload)
}

// jpegXMPBytes returns JPEG bytes carrying xmp in an APP1 segment.
func jpegXMPBytes(t *testing.T, width, height int, xmp string) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			img.Set(x, y, color.RGBA{30, 120, 200, 255})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, jpeg.Encode(&buf, img, nil))
	payload := append([]byte("http://ns.adobe.com/xap/1.0/\x00"), xmp...)
	return insertJPEGAPP1(t, buf.Bytes(), payload)
}

const provenanceXMPPacket = `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:iptc="http://iptc.org/std/Iptc4xmpCore/1.0/" iptc:DigitalSourceType="http://cv.iptc.org/news-codes/digital-source-type/trainedAlgorithmicMedia"/></rdf:RDF></x:xmpmeta>`

const plainXMPPacket = `<x:xmpmeta>ordinary photo metadata</x:xmpmeta>`

// gpsXMPPacket mixes an AI provenance node with GPS/creator history: only
// the provenance node may survive processing.
const gpsXMPPacket = `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:iptc="http://iptc.org/std/Iptc4xmpCore/1.0/" iptc:DigitalSourceType="http://cv.iptc.org/news-codes/digital-source-type/trainedAlgorithmicMedia" xmlns:exif="http://ns.adobe.com/exif/2.0/" exif:GPSLatitude="51.5074" xmlns:tiff="http://ns.adobe.com/tiff/1.0/" tiff:Artist="Jane Doe"/></rdf:RDF></x:xmpmeta>`

// digitalCapturePacket is an ordinary editor-written packet: its
// DigitalSourceType says a human captured it, so nothing may survive.
const digitalCapturePacket = `<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:iptc="http://iptc.org/std/Iptc4xmpCore/1.0/" iptc:DigitalSourceType="http://cv.iptc.org/news-codes/digital-source-type/digitalCapture"/></rdf:RDF></x:xmpmeta>`

// webpChunkPayload returns one chunk's payload from a WebP container.
func webpChunkPayload(t *testing.T, data []byte, fcc string) ([]byte, bool) {
	t.Helper()
	require.True(t, len(data) >= 12 && string(data[0:4]) == "RIFF" && string(data[8:12]) == "WEBP")
	riffEnd := 8 + int(binary.LittleEndian.Uint32(data[4:8]))
	for offset := 12; offset+8 <= riffEnd; {
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		if string(data[offset:offset+4]) == fcc {
			return data[offset+8 : offset+8+size], true
		}
		offset += 8 + size + size%2
	}
	return nil, false
}

func TestProcessor_PreservesProvenanceXMP(t *testing.T) {
	processor := media.NewProcessor()

	tests := []struct {
		name    string
		run     func(t *testing.T) []byte
		want    string
		notWant []string
		wantErr bool
	}{
		{
			name: "success - webp passthrough keeps a provenance XMP chunk",
			run: func(t *testing.T) []byte {
				base := testWebPBytes(t, 320, 200, true)
				withXMP := appendWebPChunk(t, base, "XMP ", []byte(provenanceXMPPacket))
				out, _, err := processor.ConvertToWebP(bytes.NewReader(withXMP))
				require.NoError(t, err)
				return out
			},
			want: "DigitalSourceType",
		},
		{
			name: "success - png provenance XMP survives the webp re-encode",
			run: func(t *testing.T) []byte {
				out, _, err := processor.ConvertToWebP(bytes.NewReader(pngXMPBytes(t, 320, 200, provenanceXMPPacket)))
				require.NoError(t, err)
				return out
			},
			want: "trainedAlgorithmicMedia",
		},
		{
			name: "success - jpeg provenance XMP survives the webp re-encode",
			run: func(t *testing.T) []byte {
				out, _, err := processor.ConvertToWebP(bytes.NewReader(jpegXMPBytes(t, 320, 200, provenanceXMPPacket)))
				require.NoError(t, err)
				return out
			},
			want: "trainedAlgorithmicMedia",
		},
		{
			name: "success - png provenance XMP survives a thumbnail resize",
			run: func(t *testing.T) []byte {
				out, _, err := processor.Resize(bytes.NewReader(pngXMPBytes(t, 800, 600, provenanceXMPPacket)), 370)
				require.NoError(t, err)
				return out
			},
			want: "trainedAlgorithmicMedia",
		},
		{
			name: "success - png provenance XMP survives an exact crop resize",
			run: func(t *testing.T) []byte {
				out, err := processor.CropAndResize(pngXMPBytes(t, 320, 200, provenanceXMPPacket), 320, 200)
				require.NoError(t, err)
				return out
			},
			want: "trainedAlgorithmicMedia",
		},
		{
			name: "success - plain png XMP without provenance marks is not carried",
			run: func(t *testing.T) []byte {
				out, _, err := processor.ConvertToWebP(bytes.NewReader(pngXMPBytes(t, 320, 200, plainXMPPacket)))
				require.NoError(t, err)
				return out
			},
			want: "",
		},
		{
			name: "success - plain webp XMP without provenance marks is stripped",
			run: func(t *testing.T) []byte {
				base := testWebPBytes(t, 320, 200, true)
				withXMP := appendWebPChunk(t, base, "XMP ", []byte(plainXMPPacket))
				out, _, err := processor.ConvertToWebP(bytes.NewReader(withXMP))
				require.NoError(t, err)
				return out
			},
			want: "",
		},
		{
			name: "success - a rebuilt packet drops GPS and creator history but keeps the mark",
			run: func(t *testing.T) []byte {
				base := testWebPBytes(t, 320, 200, true)
				withXMP := appendWebPChunk(t, base, "XMP ", []byte(gpsXMPPacket))
				out, _, err := processor.ConvertToWebP(bytes.NewReader(withXMP))
				require.NoError(t, err)
				return out
			},
			want:    "trainedAlgorithmicMedia",
			notWant: []string{"GPSLatitude", "51.5074", "Jane Doe"},
		},
		{
			name: "success - a digitalCapture packet is stripped whole",
			run: func(t *testing.T) []byte {
				out, _, err := processor.ConvertToWebP(bytes.NewReader(pngXMPBytes(t, 320, 200, digitalCapturePacket)))
				require.NoError(t, err)
				return out
			},
			want:    "",
			notWant: []string{"DigitalSourceType", "digitalCapture"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.run(t)
			if tt.want == "" {
				assert.NotContains(t, string(out), "ordinary photo metadata")
			} else {
				assert.Contains(t, string(out), tt.want, "provenance mark must survive processing")
			}
			for _, notWant := range tt.notWant {
				assert.NotContains(t, string(out), notWant)
			}
			decoded, _, err := image.Decode(bytes.NewReader(out))
			require.NoError(t, err, "processed output must stay a valid image")
			assert.NotZero(t, decoded.Bounds().Dx())
		})
	}
}

func TestProcessor_AppendProvenanceSetsVP8XXMPFlag(t *testing.T) {
	processor := media.NewProcessor()

	// A simple-format WebP (no VP8X) gaining an XMP chunk through the
	// PNG re-encode must grow a VP8X header declaring it — readers are
	// entitled to ignore undeclared metadata chunks.
	out, _, err := processor.ConvertToWebP(bytes.NewReader(pngXMPBytes(t, 320, 200, provenanceXMPPacket)))
	require.NoError(t, err)

	payload, ok := webpChunkPayload(t, out, "VP8X")
	require.True(t, ok, "extended container must declare the XMP chunk")
	assert.NotZero(t, payload[0]&0x04, "VP8X XMP feature bit must be set")
	_, err = ximagewebp.Decode(bytes.NewReader(out))
	require.NoError(t, err, "extended output must decode with the strict x/image decoder")
}

func TestProcessor_StampProvenance(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T) []byte
		want string
	}{
		{
			name: "success - a plain webp gains the generated mark",
			run: func(t *testing.T) []byte {
				processor := media.NewProcessor()
				return processor.StampProvenance(testWebPBytes(t, 320, 200, false))
			},
			want: "trainedAlgorithmicMedia",
		},
		{
			name: "success - stamping is idempotent",
			run: func(t *testing.T) []byte {
				processor := media.NewProcessor()
				stamped := processor.StampProvenance(testWebPBytes(t, 320, 200, false))
				return processor.StampProvenance(stamped)
			},
			want: "trainedAlgorithmicMedia",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			out := tt.run(t)
			assert.Contains(t, string(out), tt.want)
			assert.NotContains(t, string(out), "GPSLatitude")
			decoded, err := ximagewebp.Decode(bytes.NewReader(out))
			require.NoError(t, err, "stamped output must decode with the strict x/image decoder")
			assert.NotZero(t, decoded.Bounds().Dx())
		})
	}

	t.Run("success - bytes already carrying a provenance packet keep theirs", func(t *testing.T) {
		processor := media.NewProcessor()
		base := testWebPBytes(t, 320, 200, true)
		withXMP := appendWebPChunk(t, base, "XMP ", []byte(provenanceXMPPacket))
		clean, _, err := processor.ConvertToWebP(bytes.NewReader(withXMP))
		require.NoError(t, err)
		assert.Equal(t, clean, processor.StampProvenance(clean))
	})
}

func TestProcessor_ConvertToWebP_StripsMetadataChunks(t *testing.T) {
	tests := []struct {
		name string
		fcc  string
	}{
		{name: "exif", fcc: "EXIF"},
		{name: "xmp", fcc: "XMP "},
		{name: "icc", fcc: "ICCP"},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			base := testWebPBytes(t, 320, 200, true)
			withMeta := insertWebPChunk(t, base, tt.fcc, []byte("fake-metadata-payload"))

			got, metadata, err := processor.ConvertToWebP(bytes.NewReader(withMeta))
			require.NoError(t, err)
			require.NotNil(t, metadata)
			assert.Equal(t, 320, metadata.Width)
			assert.Equal(t, 200, metadata.Height)
			assert.NotContains(t, string(got), tt.fcc, "metadata chunk must be stripped")
			assert.NotEqual(t, withMeta, got, "container must be rebuilt without the metadata chunk")

			// The stripped output is still a valid, decodable image.
			decoded, _, err := image.Decode(bytes.NewReader(got))
			require.NoError(t, err)
			assert.Equal(t, 320, decoded.Bounds().Dx())
			assert.Equal(t, 200, decoded.Bounds().Dy())
		})
	}
}

func TestProcessor_ConvertToWebP_RejectsAnimated(t *testing.T) {
	processor := media.NewProcessor()

	base := testWebPBytes(t, 320, 200, true)
	// ANIM chunk: background color (4 bytes) + loop count (2 bytes).
	animated := insertWebPChunk(t, base, "ANIM", []byte{0, 0, 0, 0, 0, 0})

	_, _, err := processor.ConvertToWebP(bytes.NewReader(animated))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "animated WebP is not supported")
}

func TestProcessor_ConvertToWebP_RejectsFrameLessContainer(t *testing.T) {
	processor := media.NewProcessor()

	// VP8X-only container: flags + reserved (4) + 24-bit w-1 + 24-bit h-1.
	var payload [10]byte
	binary.LittleEndian.PutUint16(payload[4:6], uint16(9)) // width-1
	binary.LittleEndian.PutUint16(payload[6:8], uint16(9)) // height-1
	frameLess := append([]byte("RIFF\x00\x00\x00\x00WEBP"), payload[:]...)
	binary.LittleEndian.PutUint32(frameLess[4:8], uint32(len(frameLess)-8))
	// Append the VP8X chunk itself.
	frameLess = append(frameLess[:12], append([]byte("VP8X\x0a\x00\x00\x00"), payload[:]...)...)
	binary.LittleEndian.PutUint32(frameLess[4:8], uint32(len(frameLess)-8))

	_, _, err := processor.ConvertToWebP(bytes.NewReader(frameLess))
	require.Error(t, err)
	assert.Contains(t, err.Error(), "no image frame")
}

func TestProcessor_ConvertToWebP_RejectsMalformedContainers(t *testing.T) {
	tests := []struct {
		name    string
		corrupt func([]byte) []byte
		wantErr string
	}{
		{
			name: "riff size overruns the file",
			corrupt: func(b []byte) []byte {
				out := append([]byte(nil), b...)
				binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)+1000))
				return out
			},
			wantErr: "RIFF size overruns",
		},
		{
			name: "chunk overruns the container",
			corrupt: func(b []byte) []byte {
				out := append([]byte(nil), b...)
				// Inflate the first chunk's size field.
				binary.LittleEndian.PutUint32(out[16:20], 0xFFFFFF)
				return out
			},
			wantErr: "overruns the container",
		},
		{
			name: "truncated chunk header",
			corrupt: func(b []byte) []byte {
				out := append([]byte("RIFF"), 5, 0, 0, 0)
				out = append(out, []byte("WEBP")...)
				out = append(out, 0)
				return out
			},
			wantErr: "truncated chunk header",
		},
		{
			name: "missing chunk padding",
			corrupt: func(b []byte) []byte {
				// Odd-sized payload whose padding byte lies beyond the
				// declared RIFF size.
				out := append([]byte("RIFF"), 13, 0, 0, 0)
				out = append(out, []byte("WEBP")...)
				out = append(out, []byte("VP8 ")...)
				out = append(out, 1, 0, 0, 0)
				out = append(out, 0xAB)
				return out
			},
			wantErr: "missing its padding byte",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()
			input := tt.corrupt(testWebPBytes(t, 64, 64, false))
			_, _, err := processor.ConvertToWebP(bytes.NewReader(input))
			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantErr)
		})
	}
}

func TestProcessor_ConvertToWebP_CorruptFramePayload(t *testing.T) {
	processor := media.NewProcessor()

	// A container whose frame chunk exists but is too short to hold a VP8
	// frame header: the chunk walker accepts it (frame present, no metadata),
	// then the header-only decode must reject the truncated frame.
	out := append([]byte("RIFF"), 14, 0, 0, 0)
	out = append(out, []byte("WEBP")...)
	out = append(out, []byte("VP8 ")...)
	out = append(out, 2, 0, 0, 0)
	out = append(out, 0xAB, 0xAB)

	_, _, err := processor.ConvertToWebP(bytes.NewReader(out))
	require.Error(t, err)
}

func TestProcessor_ExtractMetadata(t *testing.T) {
	tests := []struct {
		name    string
		width   int
		height  int
		wantErr bool
	}{
		{
			name:    "extracts metadata from png",
			width:   100,
			height:  200,
			wantErr: false,
		},
		{
			name:    "extracts metadata from square image",
			width:   150,
			height:  150,
			wantErr: false,
		},
		{
			name:    "extracts metadata from large image",
			width:   1920,
			height:  1080,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			img := image.NewRGBA(image.Rect(0, 0, tt.width, tt.height))
			c := color.RGBA{255, 0, 0, 255}
			for y := range tt.height {
				for x := range tt.width {
					img.Set(x, y, c)
				}
			}

			var buf bytes.Buffer
			err := png.Encode(&buf, img)
			require.NoError(t, err, "Failed to create test image")

			reader := bytes.NewReader(buf.Bytes())
			metadata, err := processor.ExtractMetadata(reader)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, metadata, "Processor.ExtractMetadata() returned nil metadata")

			assert.Equal(t, tt.width, metadata.Width, "Processor.ExtractMetadata() Width")
			assert.Equal(t, tt.height, metadata.Height, "Processor.ExtractMetadata() Height")
		})
	}
}

func TestProcessor_ExtractMetadata_InvalidImage(t *testing.T) {
	processor := media.NewProcessor()

	invalidData := []byte("not an image")
	reader := bytes.NewReader(invalidData)

	_, err := processor.ExtractMetadata(reader)

	assert.Error(t, err, "Processor.ExtractMetadata() expected error for invalid image")
}

func TestProcessor_ExtractMetadata_EmptyData(t *testing.T) {
	processor := media.NewProcessor()

	emptyData := []byte{}
	reader := bytes.NewReader(emptyData)

	_, err := processor.ExtractMetadata(reader)

	assert.Error(t, err, "Processor.ExtractMetadata() expected error for empty data")
}

func TestProcessor_ExtractMetadata_ReadError(t *testing.T) {
	processor := media.NewProcessor()

	_, err := processor.ExtractMetadata(&processorErrorReader{})

	assert.Error(t, err, "Processor.ExtractMetadata() expected error for unreadable input")
}

func TestProcessor_ConvertToWebP(t *testing.T) {
	tests := []struct {
		name    string
		width   int
		height  int
		wantErr bool
	}{
		{
			name:    "converts png to webp",
			width:   100,
			height:  100,
			wantErr: false,
		},
		{
			name:    "converts large image",
			width:   1920,
			height:  1080,
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			img := image.NewRGBA(image.Rect(0, 0, tt.width, tt.height))
			c := color.RGBA{255, 0, 0, 255}
			for y := range tt.height {
				for x := range tt.width {
					img.Set(x, y, c)
				}
			}

			var buf bytes.Buffer
			err := png.Encode(&buf, img)
			require.NoError(t, err, "Failed to create test image")

			reader := bytes.NewReader(buf.Bytes())
			webpData, metadata, err := processor.ConvertToWebP(reader)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.NotEmpty(t, webpData, "Processor.ConvertToWebP() returned empty WebP data")
			require.NotNil(t, metadata, "Processor.ConvertToWebP() returned nil metadata")

			assert.Equal(t, tt.width, metadata.Width, "Processor.ConvertToWebP() metadata width")
			assert.Equal(t, tt.height, metadata.Height, "Processor.ConvertToWebP() metadata height")
		})
	}
}

func TestProcessor_ConvertToWebP_InvalidImage(t *testing.T) {
	processor := media.NewProcessor()

	invalidData := []byte("not an image")
	reader := bytes.NewReader(invalidData)

	_, _, err := processor.ConvertToWebP(reader)

	assert.Error(t, err, "Processor.ConvertToWebP() expected error for invalid image")
}

func TestProcessor_ConvertToWebP_ReadError(t *testing.T) {
	processor := media.NewProcessor()

	_, _, err := processor.ConvertToWebP(&processorErrorReader{})

	assert.Error(t, err, "Processor.ConvertToWebP() expected error for unreadable input")
}

func TestProcessor_ConvertToWebP_MalformedWebPHeader(t *testing.T) {
	processor := media.NewProcessor()

	// Full 12-byte WebP magic followed by garbage: the passthrough sniff
	// matches, then the header-only decode must reject the corrupt container.
	corrupt := append([]byte("RIFF\x00\x00\x00\x00WEBP"), []byte("not a real chunk")...)
	_, _, err := processor.ConvertToWebP(bytes.NewReader(corrupt))
	assert.Error(t, err, "Processor.ConvertToWebP() expected error for corrupt WebP container")
}

func TestProcessor_ConvertToWebP_ReadErrorAfterHeader(t *testing.T) {
	processor := media.NewProcessor()

	// A WebP-magic stream that errors after the 12-byte header.
	_, _, err := processor.ConvertToWebP(&errorAfterHeaderReader{})
	assert.Error(t, err, "Processor.ConvertToWebP() expected error for mid-stream failure")
}

// errorAfterHeaderReader yields the 12-byte WebP header cleanly, then fails
// on every subsequent read.
type errorAfterHeaderReader struct {
	headerSent bool
}

func (e *errorAfterHeaderReader) Read(p []byte) (n int, err error) {
	header := []byte("RIFF\x00\x00\x00\x00WEBP")
	if !e.headerSent && len(p) >= len(header) {
		e.headerSent = true
		copy(p, header)
		return len(header), nil
	}
	return 0, errors.New("forced mid-stream read error")
}

func TestProcessor_ConvertToWebP_SmallDimensions(t *testing.T) {
	processor := media.NewProcessor()

	// Create a very small image (1x1 pixel) to test edge case
	img := image.NewRGBA(image.Rect(0, 0, 1, 1))
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})

	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	require.NoError(t, err, "Failed to create test image")

	reader := bytes.NewReader(buf.Bytes())
	webpData, metadata, err := processor.ConvertToWebP(reader)

	// Small images should work fine
	require.NoError(t, err, "Processor.ConvertToWebP() should handle small images")
	assert.NotNil(t, metadata, "Processor.ConvertToWebP() should return metadata for small images")
	assert.NotEmpty(t, webpData, "Processor.ConvertToWebP() should return WebP data for small images")
}

func TestProcessor_ConvertToWebP_LargeDimensions(t *testing.T) {
	processor := media.NewProcessor()

	// Create a larger image to test with
	img := image.NewRGBA(image.Rect(0, 0, 10000, 10000))
	// Only set one pixel to avoid large memory usage
	img.Set(0, 0, color.RGBA{255, 0, 0, 255})

	var buf bytes.Buffer
	err := png.Encode(&buf, img)
	require.NoError(t, err, "Failed to create test image")

	reader := bytes.NewReader(buf.Bytes())
	webpData, metadata, err := processor.ConvertToWebP(reader)

	// Large images should work, but if webp.Encode fails, that's the path we're testing
	if err != nil {
		assert.Error(t, err, "Processor.ConvertToWebP() may error for very large images")
	} else {
		assert.NotNil(t, metadata, "Processor.ConvertToWebP() should return metadata")
		_ = webpData
	}
}

func TestProcessor_GenerateHash(t *testing.T) {
	tests := []struct {
		name    string
		data    []byte
		wantErr bool
	}{
		{
			name:    "generates hash for valid data",
			data:    []byte("test content"),
			wantErr: false,
		},
		{
			name:    "generates hash for empty data",
			data:    []byte{},
			wantErr: false,
		},
		{
			name:    "generates hash for large data",
			data:    bytes.Repeat([]byte("a"), 100*1024),
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			reader := bytes.NewReader(tt.data)
			hash, err := processor.GenerateHash(reader)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			assert.NotEmpty(t, hash, "Processor.GenerateHash() returned empty hash")
			assert.Equal(t, 64, len(hash), "Processor.GenerateHash() hash length (SHA-256 = 64 hex chars)")
		})
	}
}

func TestProcessor_GenerateHash_ReadError(t *testing.T) {
	processor := media.NewProcessor()

	reader := &processorErrorReader{}
	_, err := processor.GenerateHash(reader)

	assert.Error(t, err, "Processor.GenerateHash() expected error for reader that fails")
}

func TestNewProcessor(t *testing.T) {
	processor := media.NewProcessor()

	assert.NotNil(t, processor, "NewProcessor() returned nil")
}

func TestProcessor_Resize(t *testing.T) {
	tests := []struct {
		name        string
		width       int
		height      int
		maxWidth    int
		wantWidth   int
		wantHeight  int
		wantErr     bool
		invalidData bool
		readError   bool
	}{
		{
			name:       "resize large image to maxWidth",
			width:      1920,
			height:     1080,
			maxWidth:   800,
			wantWidth:  800,
			wantHeight: 450,
			wantErr:    false,
		},
		{
			name:       "no upscale - smaller image passes through",
			width:      100,
			height:     80,
			maxWidth:   800,
			wantWidth:  100,
			wantHeight: 80,
			wantErr:    false,
		},
		{
			name:       "exact width passes through",
			width:      800,
			height:     600,
			maxWidth:   800,
			wantWidth:  800,
			wantHeight: 600,
			wantErr:    false,
		},
		{
			name:       "aspect ratio preserved",
			width:      1600,
			height:     900,
			maxWidth:   800,
			wantWidth:  800,
			wantHeight: 450,
			wantErr:    false,
		},
		{
			name:       "resize square image",
			width:      1000,
			height:     1000,
			maxWidth:   500,
			wantWidth:  500,
			wantHeight: 500,
			wantErr:    false,
		},
		{
			name:        "invalid image bytes",
			invalidData: true,
			wantErr:     true,
		},
		{
			name:      "unreadable input",
			readError: true,
			wantErr:   true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			var reader *bytes.Reader
			if tt.readError {
				_, _, err := processor.Resize(&processorErrorReader{}, tt.maxWidth)
				require.Error(t, err)
				return
			}
			if tt.invalidData {
				reader = bytes.NewReader([]byte("not an image"))
			} else {
				img := image.NewRGBA(image.Rect(0, 0, tt.width, tt.height))
				c := color.RGBA{255, 0, 0, 255}
				for y := range tt.height {
					for x := range tt.width {
						img.Set(x, y, c)
					}
				}

				var buf bytes.Buffer
				err := png.Encode(&buf, img)
				require.NoError(t, err, "Failed to create test image")

				reader = bytes.NewReader(buf.Bytes())
			}

			webpData, metadata, err := processor.Resize(reader, tt.maxWidth)

			if tt.wantErr {
				assert.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.NotNil(t, metadata, "Processor.Resize() returned nil metadata")
			assert.NotEmpty(t, webpData, "Processor.Resize() returned empty WebP data")

			assert.Equal(t, tt.wantWidth, metadata.Width, "Processor.Resize() width")
			assert.Equal(t, tt.wantHeight, metadata.Height, "Processor.Resize() height")

			// Verify output is valid WebP by decoding it back
			decoded, _, err := image.Decode(bytes.NewReader(webpData))
			require.NoError(t, err, "Output is not valid decodable image")
			decodedBounds := decoded.Bounds()
			assert.Equal(t, tt.wantWidth, decodedBounds.Dx(), "Decoded WebP width mismatch")
			assert.Equal(t, tt.wantHeight, decodedBounds.Dy(), "Decoded WebP height mismatch")
		})
	}
}

type processorErrorReader struct{}

func (e *processorErrorReader) Read(p []byte) (n int, err error) {
	return 0, errors.New("forced read error")
}

// testWebPBytes encodes a solid-color image (optionally with alpha) as WebP
// through the same encoder the processor uses, so tests exercise the real
// pipeline. Images with alpha encode as VP8X (extended container).
func testWebPBytes(t *testing.T, width, height int, withAlpha bool) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, width, height))
	for y := range height {
		for x := range width {
			a := uint8(255)
			if withAlpha && (x+y)%3 == 0 {
				a = 128
			}
			img.Set(x, y, color.RGBA{200, 30, 30, a})
		}
	}
	var buf bytes.Buffer
	require.NoError(t, webp.Encode(&buf, img, &webp.EncoderOptions{Quality: 80, Method: 4}))
	return buf.Bytes()
}

func TestProcessor_ConvertToWebP_WebPPassthrough(t *testing.T) {
	processor := media.NewProcessor()

	input := testWebPBytes(t, 640, 360, false)
	got, metadata, err := processor.ConvertToWebP(bytes.NewReader(input))
	require.NoError(t, err)
	require.NotNil(t, metadata)
	assert.Equal(t, 640, metadata.Width)
	assert.Equal(t, 360, metadata.Height)
	// Already-WebP input passes through byte-identical: the fixture carries
	// no metadata chunks, so the sanitizer has nothing to strip — no
	// re-encode, no generation loss.
	assert.Equal(t, input, got)
	assert.Equal(t, 640, metadata.Width)
	assert.Equal(t, 360, metadata.Height)
	decoded, err := ximagewebp.Decode(bytes.NewReader(got))
	require.NoError(t, err, "passthrough output must decode with the strict x/image decoder (browser-compatible)")
	assert.Equal(t, 640, decoded.Bounds().Dx())
	assert.Equal(t, 360, decoded.Bounds().Dy())
}

func TestProcessor_ConvertToWebP_VP8XAlphaPassthrough(t *testing.T) {
	processor := media.NewProcessor()

	input := testWebPBytes(t, 740, 468, true)
	require.True(t, len(input) >= 12 && string(input[8:12]) == "WEBP")
	got, metadata, err := processor.ConvertToWebP(bytes.NewReader(input))
	require.NoError(t, err)
	require.NotNil(t, metadata)
	assert.Equal(t, 740, metadata.Width)
	assert.Equal(t, 468, metadata.Height)
	// Alpha-bearing WebP passes through byte-identical like opaque WebP:
	// no quantization, no VP8L — the plane is never touched.
	assert.Equal(t, input, got)
	decoded, err := ximagewebp.Decode(bytes.NewReader(got))
	require.NoError(t, err, "passthrough output must decode with the strict x/image decoder (browser-compatible)")
	assert.Equal(t, 740, decoded.Bounds().Dx())
	assert.Equal(t, 468, decoded.Bounds().Dy())
}

func TestProcessor_Resize_VP8XAlphaInput(t *testing.T) {
	processor := media.NewProcessor()

	input := testWebPBytes(t, 740, 468, true)
	// Resize must decode the extended WebP through the explicit x/image driver
	// (the deepteams decoder fails on VP8X+ALPH files — the Feedback #9 bug).
	resized, metadata, err := processor.Resize(bytes.NewReader(input), 370)
	require.NoError(t, err)
	require.NotNil(t, metadata)
	assert.Equal(t, 370, metadata.Width)
	assert.Equal(t, 234, metadata.Height)
	assert.NotEmpty(t, resized)

	decoded, _, err := image.Decode(bytes.NewReader(resized))
	require.NoError(t, err)
	assert.Equal(t, 370, decoded.Bounds().Dx())
	assert.Equal(t, 234, decoded.Bounds().Dy())
}

func TestProcessor_ExtractMetadata_VP8XAlphaInput(t *testing.T) {
	processor := media.NewProcessor()

	input := testWebPBytes(t, 628, 506, true)
	metadata, err := processor.ExtractMetadata(bytes.NewReader(input))
	require.NoError(t, err)
	require.NotNil(t, metadata)
	assert.Equal(t, 628, metadata.Width)
	assert.Equal(t, 506, metadata.Height)
}

func TestProcessor_CropToOpenGraph(t *testing.T) {
	tests := []struct {
		name      string
		width     int
		height    int
		webpInput bool
		invalid   bool
		wantErr   bool
	}{
		{
			name:   "ultrawide 4:1 trims the sides",
			width:  2000,
			height: 500,
		},
		{
			name:   "landscape 16:9 trims the sides",
			width:  960,
			height: 540,
		},
		{
			name:   "square trims top and bottom",
			width:  800,
			height: 800,
		},
		{
			name:   "portrait trims top and bottom",
			width:  600,
			height: 800,
		},
		{
			name:   "already 1200x630 passes through the crop",
			width:  1200,
			height: 630,
		},
		{
			name:      "webp input",
			width:     800,
			height:    600,
			webpInput: true,
		},
		{
			name:    "error - invalid image bytes",
			invalid: true,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()

			var input []byte
			if tt.invalid {
				input = []byte("not an image")
			} else if tt.webpInput {
				input = testWebPBytes(t, tt.width, tt.height, false)
			} else {
				img := image.NewRGBA(image.Rect(0, 0, tt.width, tt.height))
				c := color.RGBA{30, 120, 200, 255}
				for y := range tt.height {
					for x := range tt.width {
						img.Set(x, y, c)
					}
				}
				var buf bytes.Buffer
				err := png.Encode(&buf, img)
				require.NoError(t, err, "Failed to create test image")
				input = buf.Bytes()
			}

			cropped, err := processor.CropToOpenGraph(input)

			if tt.wantErr {
				require.Error(t, err)
				return
			}

			require.NoError(t, err)
			require.NotEmpty(t, cropped)
			assert.True(t, len(cropped) >= 12 && string(cropped[0:4]) == "RIFF" && string(cropped[8:12]) == "WEBP", "Output is not a WebP file")

			decoded, _, err := image.Decode(bytes.NewReader(cropped))
			require.NoError(t, err, "Output is not a valid decodable image")
			assert.Equal(t, media.OGImageWidth, decoded.Bounds().Dx(), "Open Graph width mismatch")
			assert.Equal(t, media.OGImageHeight, decoded.Bounds().Dy(), "Open Graph height mismatch")
		})
	}
}

// hugeDimsPNG builds a minimal PNG whose IHDR declares width×height without
// any pixel data — enough for DecodeConfig, a decompression bomb for a full
// decode if the pixel budget is not enforced.
func hugeDimsPNG(t *testing.T, width, height int) []byte {
	t.Helper()

	var buf bytes.Buffer
	buf.Write([]byte{0x89, 'P', 'N', 'G', '\r', '\n', 0x1a, '\n'})

	ihdr := make([]byte, 13)
	binary.BigEndian.PutUint32(ihdr[0:4], uint32(width))
	binary.BigEndian.PutUint32(ihdr[4:8], uint32(height))
	ihdr[8] = 8 // bit depth
	ihdr[9] = 6 // color type: RGBA

	writeChunk := func(typ string, data []byte) {
		var lenb [4]byte
		binary.BigEndian.PutUint32(lenb[:], uint32(len(data)))
		buf.Write(lenb[:])
		buf.WriteString(typ)
		buf.Write(data)
		var crc [4]byte
		binary.BigEndian.PutUint32(crc[:], crc32.ChecksumIEEE(append([]byte(typ), data...)))
		buf.Write(crc[:])
	}

	writeChunk("IHDR", ihdr)

	// A single-row IDAT keeps the container structurally valid; DecodeConfig
	// only reads the IHDR, and a full decode is what the budget must prevent.
	var zbuf bytes.Buffer
	zw := zlib.NewWriter(&zbuf)
	_, _ = zw.Write([]byte{0})
	_ = zw.Close()
	writeChunk("IDAT", zbuf.Bytes())

	writeChunk("IEND", nil)
	return buf.Bytes()
}

func TestProcessor_DecompressionBomb(t *testing.T) {
	// A tiny upload declaring 100000×10000 pixels (1 GP) must be rejected by
	// the pixel budget before the full decode allocates width×height memory.
	data := hugeDimsPNG(t, 100000, 10000)
	p := &media.Processor{}

	tests := []struct {
		name string
		call func(t *testing.T) error
	}{
		{
			name: "ConvertToWebP rejects",
			call: func(t *testing.T) error {
				_, _, err := p.ConvertToWebP(bytes.NewReader(data))
				return err
			},
		},
		{
			name: "Resize rejects",
			call: func(t *testing.T) error {
				_, _, err := p.Resize(bytes.NewReader(data), 96)
				return err
			},
		},
		{
			name: "CropToOpenGraph rejects",
			call: func(t *testing.T) error {
				_, err := p.CropToOpenGraph(data)
				return err
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := tt.call(t)
			require.Error(t, err)
			assert.ErrorContains(t, err, "image dimensions exceed")
		})
	}
}

// makeTestPNGForProcessor builds solid-color PNG bytes at the given size.
func makeTestPNGForProcessor(t *testing.T, width, height int) []byte {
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

func TestProcessor_CropToRatio(t *testing.T) {
	processor := media.NewProcessor()

	t.Run("error - non-positive ratio", func(t *testing.T) {
		_, err := processor.CropToRatio(makeTestPNGForProcessor(t, 100, 100), 0)
		require.Error(t, err)
	})

	t.Run("error - undecodable bytes", func(t *testing.T) {
		_, err := processor.CropToRatio([]byte("not an image"), 16.0/9.0)
		require.Error(t, err)
	})

	t.Run("error - truncated image body", func(t *testing.T) {
		full := makeTestPNGForProcessor(t, 800, 800)
		_, err := processor.CropToRatio(full[:len(full)/2], 16.0/9.0)
		require.Error(t, err)
	})

	t.Run("matching WebP passes through untouched", func(t *testing.T) {
		input := testWebPBytes(t, 800, 450, false)
		out, err := processor.CropToRatio(input, 16.0/9.0)
		require.NoError(t, err)
		assert.Equal(t, input, out)
	})

	t.Run("matching PNG is re-encoded without cropping", func(t *testing.T) {
		out, err := processor.CropToRatio(makeTestPNGForProcessor(t, 800, 450), 16.0/9.0)
		require.NoError(t, err)
		metadata, err := processor.ExtractMetadata(bytes.NewReader(out))
		require.NoError(t, err)
		assert.Equal(t, 800, metadata.Width)
		assert.Equal(t, 450, metadata.Height)
		assert.True(t, len(out) >= 12 && string(out[0:4]) == "RIFF" && string(out[8:12]) == "WEBP")
	})

	t.Run("mismatched ratio center-crops", func(t *testing.T) {
		out, err := processor.CropToRatio(makeTestPNGForProcessor(t, 800, 800), 16.0/9.0)
		require.NoError(t, err)
		metadata, err := processor.ExtractMetadata(bytes.NewReader(out))
		require.NoError(t, err)
		assert.Equal(t, 800, metadata.Width)
		assert.Equal(t, 450, metadata.Height)
	})
}

func TestProcessor_CropAndResizeExactPassthrough(t *testing.T) {
	processor := media.NewProcessor()
	input := testWebPBytes(t, 400, 300, false)

	out, err := processor.CropAndResize(input, 400, 300)
	require.NoError(t, err)
	assert.Equal(t, input, out, "exact-size WebP input must pass through without a resample")
}

func TestProcessor_CropToAspect(t *testing.T) {
	tests := []struct {
		name         string
		width        int
		height       int
		targetWidth  int
		targetHeight int
		wantWidth    int
		wantHeight   int
		wantSame     bool
		wantErr      bool
	}{
		{
			name:         "matching ratio passes through untouched",
			width:        800,
			height:       450,
			targetWidth:  16,
			targetHeight: 9,
			wantWidth:    800,
			wantHeight:   450,
			wantSame:     true,
		},
		{
			name:         "square crops to landscape ratio",
			width:        800,
			height:       800,
			targetWidth:  16,
			targetHeight: 9,
			wantWidth:    800,
			wantHeight:   450,
		},
		{
			name:         "landscape crops to square ratio",
			width:        900,
			height:       450,
			targetWidth:  1,
			targetHeight: 1,
			wantWidth:    450,
			wantHeight:   450,
		},
		{
			name:         "error - invalid target",
			width:        800,
			height:       450,
			targetWidth:  0,
			targetHeight: 9,
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()
			input := makeTestPNGForProcessor(t, tt.width, tt.height)

			out, err := processor.CropToAspect(input, tt.targetWidth, tt.targetHeight)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			if tt.wantSame {
				// PNG input is re-encoded to WebP without cropping; the
				// dimensions must be unchanged.
				metadata, err := processor.ExtractMetadata(bytes.NewReader(out))
				require.NoError(t, err)
				assert.Equal(t, tt.width, metadata.Width)
				assert.Equal(t, tt.height, metadata.Height)
				return
			}

			metadata, err := processor.ExtractMetadata(bytes.NewReader(out))
			require.NoError(t, err)
			assert.Equal(t, tt.wantWidth, metadata.Width)
			assert.Equal(t, tt.wantHeight, metadata.Height)
		})
	}
}

func TestProcessor_CropAndResize(t *testing.T) {
	tests := []struct {
		name       string
		width      int
		height     int
		wantWidth  int
		wantHeight int
		wantErr    bool
	}{
		{
			name:       "portrait source resizes to exact landscape",
			width:      600,
			height:     800,
			wantWidth:  400,
			wantHeight: 300,
		},
		{
			name:       "already exact size keeps dimensions",
			width:      400,
			height:     300,
			wantWidth:  400,
			wantHeight: 300,
		},
		{
			name:    "error - invalid size",
			width:   800,
			height:  450,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			processor := media.NewProcessor()
			input := makeTestPNGForProcessor(t, tt.width, tt.height)

			targetWidth, targetHeight := tt.wantWidth, tt.wantHeight
			if tt.wantErr {
				targetWidth, targetHeight = 0, 300
			}
			out, err := processor.CropAndResize(input, targetWidth, targetHeight)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			metadata, err := processor.ExtractMetadata(bytes.NewReader(out))
			require.NoError(t, err)
			assert.Equal(t, tt.wantWidth, metadata.Width)
			assert.Equal(t, tt.wantHeight, metadata.Height)
		})
	}
}
