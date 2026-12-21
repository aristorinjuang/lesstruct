package media

import (
	"bytes"
	"compress/zlib"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/xml"
	"errors"
	"fmt"
	"image"
	_ "image/gif"
	_ "image/jpeg"
	_ "image/png"
	"io"
	"math"
	"strings"

	"github.com/deepteams/webp"
	"golang.org/x/image/draw"
	ximagewebp "golang.org/x/image/webp"
)

const (
	// OGImageWidth and OGImageHeight are the exact dimensions of an Open Graph
	// social preview image (1200x630, ~1.91:1).
	OGImageWidth  = 1200
	OGImageHeight = 630

	// vp8xAlphaFlag and vp8xXMPFlag are the VP8X feature-flag bits for an
	// alpha plane and an XMP metadata chunk (payload byte 0, MSB first:
	// reserved, reserved, ICC, alpha, EXIF, XMP, animation, reserved).
	vp8xAlphaFlag = 0x10
	vp8xXMPFlag   = 0x04

	// generatedProvenancePacket is the minimal XMP packet stamped on
	// images this server itself generates: an IPTC DigitalSourceType of
	// trainedAlgorithmicMedia plus the creating tool. It is the mark
	// AI Act Article 50 requires on generated content, written in our
	// own bytes so it survives providers whose output carries no usable
	// packet.
	generatedProvenancePacket = `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?><x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#"><rdf:Description rdf:about="" xmlns:iptc="http://iptc.org/std/Iptc4xmpCore/1.0/" xmlns:xmp="http://ns.adobe.com/xap/1.0/"><iptc:DigitalSourceType>http://cv.iptc.org/news-codes/digital-source-type/trainedAlgorithmicMedia</iptc:DigitalSourceType><xmp:CreatorTool>Lesstruct</xmp:CreatorTool></rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
)

var (
	// jpegXMPNamespace is the APP1 segment header every XMP packet in a
	// JPEG starts with.
	jpegXMPNamespace = []byte("http://ns.adobe.com/xap/1.0/\x00")

	// pngXMPKeyword is the PNG text-chunk keyword holding the XMP packet.
	pngXMPKeyword = "XML:com.adobe.xmp"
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
// chunks (EXIF/ICC always; XMP replaced by a rebuilt packet holding only
// its AI provenance nodes — see sanitizeProvenancePacket) that the previous
// decode-re-encode pipeline would have discarded — including GPS-bearing
// EXIF that would otherwise be served to every visitor. The original packet
// is never kept whole: ordinary photo XMP routinely carries provenance-
// sounding field names (every modern editor writes a DigitalSourceType)
// alongside GPS and creator history, and keeping it would serve all of
// that. Files without metadata pass through byte-identical. Animated
// containers and frame-less (truncated) containers are rejected with clear
// errors instead of failing later at the thumbnail stage.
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
		keptXMP  bool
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
		case "EXIF", "ICCP":
			dropped = true
			offset = paddedEnd
			continue
		case "XMP ":
			cleaned := sanitizeProvenancePacket(data[payloadStart:payloadEnd])
			if cleaned == nil {
				dropped = true
				offset = paddedEnd
				continue
			}
			keptXMP = true
			if !bytes.Equal(cleaned, data[payloadStart:payloadEnd]) {
				dropped = true
			}
			out = append(out, "XMP "...)
			var sizeBytes [4]byte
			binary.LittleEndian.PutUint32(sizeBytes[:], uint32(len(cleaned)))
			out = append(out, sizeBytes[:]...)
			out = append(out, cleaned...)
			if len(cleaned)%2 == 1 {
				out = append(out, 0)
			}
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
	out = ensureVP8XXMP(out, keptXMP)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out, nil
}

// sanitizeProvenancePacket rebuilds an XMP packet holding only its AI
// provenance nodes and returns it, or nil when the packet carries none.
// Two node kinds survive: an iptc:DigitalSourceType whose value is an
// AI source (trainedAlgorithmicMedia or a composite built with one —
// the field name alone proves nothing, since editors write
// digitalCapture on ordinary photos), and whole elements in the C2PA
// namespace (unless one contains location/identity fields). Everything
// else — GPS, creator, device history — is dropped with the packet.
func sanitizeProvenancePacket(xmp []byte) []byte {
	if len(xmp) == 0 {
		return nil
	}
	var children []string
	for _, value := range digitalSourceTypeValues(xmp) {
		children = append(children, "<iptc:DigitalSourceType>"+xmlText(value)+"</iptc:DigitalSourceType>")
	}
	prefix, uri, elements := c2paElements(xmp)
	children = append(children, elements...)
	if len(children) == 0 {
		return nil
	}
	descAttrs := `xmlns:iptc="http://iptc.org/std/Iptc4xmpCore/1.0/"`
	if uri != "" {
		descAttrs += ` xmlns:` + prefix + `="` + xmlText(uri) + `"`
	}
	packet := `<?xpacket begin="` + "\ufeff" + `" id="W5M0MpCehiHzreSzNTczkc9d"?>` +
		`<x:xmpmeta xmlns:x="adobe:ns:meta/"><rdf:RDF xmlns:rdf="http://www.w3.org/1999/02/22-rdf-syntax-ns#">` +
		`<rdf:Description rdf:about="" ` + descAttrs + `>` + strings.Join(children, "") +
		`</rdf:Description></rdf:RDF></x:xmpmeta><?xpacket end="w"?>`
	return []byte(packet)
}

// isAISourceType reports whether a DigitalSourceType value denotes
// AI-generated or AI-composited media (the IPTC trainedAlgorithmicMedia
// family), as opposed to a human capture.
func isAISourceType(value string) bool {
	lower := strings.ToLower(value)
	return strings.Contains(lower, "trainedalgorithmicmedia") ||
		strings.Contains(lower, "compositewithtrainedalgorithm")
}

// digitalSourceTypeValues returns every AI DigitalSourceType value in
// the packet, in attribute (`iptc:DigitalSourceType="…"`) or element
// (`<iptc:DigitalSourceType>…</iptc:DigitalSourceType>`) form.
func digitalSourceTypeValues(xmp []byte) []string {
	lower := bytes.ToLower(xmp)
	var values []string
	for search := 0; search < len(lower); {
		idx := bytes.Index(lower[search:], []byte("digitalsourcetype"))
		if idx < 0 {
			break
		}
		pos := search + idx + len("digitalsourcetype")
		rest := xmp[pos:]
		quote := bytes.IndexByte(rest, '"')
		angle := bytes.IndexByte(rest, '>')
		switch {
		case quote >= 0 && (angle < 0 || quote < angle):
			end := bytes.IndexByte(rest[quote+1:], '"')
			if end < 0 {
				return values
			}
			if value := string(rest[quote+1 : quote+1+end]); isAISourceType(value) {
				values = append(values, value)
			}
			search = pos + quote + 1 + end + 1
		case angle >= 0:
			end := bytes.IndexByte(rest[angle+1:], '<')
			if end < 0 {
				return values
			}
			if value := string(rest[angle+1 : angle+1+end]); isAISourceType(value) {
				values = append(values, value)
			}
			search = pos + angle + 1 + end
		default:
			return values
		}
	}
	return values
}

// c2paElements returns the packet's whole elements in the C2PA
// namespace (prefix and namespace URI as declared, defaulting to the
// conventional "c2pa" prefix), skipping any element that carries
// location or device-identity fields. Elements are returned verbatim:
// they are the issuer's own assertions.
func c2paElements(xmp []byte) (string, string, []string) {
	prefix, uri := "c2pa", ""
	if p, u, ok := c2paNamespaceDecl(xmp); ok {
		prefix, uri = p, u
	}
	open := "<" + prefix + ":"
	var elements []string
	for search := 0; search < len(xmp); {
		idx := bytes.Index(xmp[search:], []byte(open))
		if idx < 0 {
			break
		}
		start := search + idx
		element, end, ok := scanXMLElement(xmp[start:])
		if !ok {
			break
		}
		if !c2paElementHasPrivateFields(element) {
			elements = append(elements, element)
		}
		search = start + end
	}
	return prefix, uri, elements
}

// c2paNamespaceDecl finds the xmlns declaration whose URI names the
// C2PA namespace and returns its prefix and URI.
func c2paNamespaceDecl(xmp []byte) (string, string, bool) {
	lower := bytes.ToLower(xmp)
	for search := 0; search < len(lower); {
		idx := bytes.Index(lower[search:], []byte("c2pa"))
		if idx < 0 {
			return "", "", false
		}
		pos := search + idx
		// The namespace URI sits in an xmlns:prefix="…" declaration:
		// walk back to its opening quote and prefix.
		if declStart := bytes.LastIndex(lower[:pos], []byte("xmlns:")); declStart >= 0 {
			rest := xmp[declStart+len("xmlns:"):]
			eq := bytes.IndexByte(rest, '=')
			quote := bytes.IndexByte(rest, '"')
			if eq > 0 && quote > eq {
				if end := bytes.IndexByte(rest[quote+1:], '"'); end >= 0 {
					uri := string(rest[quote+1 : quote+1+end])
					if strings.Contains(strings.ToLower(uri), "c2pa") {
						return string(rest[:eq]), uri, true
					}
				}
			}
		}
		search = pos + len("c2pa")
	}
	return "", "", false
}

// scanXMLElement returns the first complete element at the start of
// data (which begins with "<prefix:") and its length, handling
// self-closing tags and same-name nesting.
func scanXMLElement(data []byte) (string, int, bool) {
	// Qualified name runs to whitespace, '/', or '>'.
	nameEnd := 1
	for nameEnd < len(data) && !strings.ContainsRune(" \t\r\n/>", rune(data[nameEnd])) {
		nameEnd++
	}
	if nameEnd >= len(data) {
		return "", 0, false
	}
	qname := string(data[1:nameEnd])
	tagEnd := bytes.IndexByte(data, '>')
	if tagEnd < 0 {
		return "", 0, false
	}
	if data[tagEnd-1] == '/' {
		return string(data[:tagEnd+1]), tagEnd + 1, true
	}
	open := "<" + qname
	closeTag := "</" + qname + ">"
	depth := 1
	for pos := tagEnd + 1; pos < len(data); {
		nextOpen := bytes.Index(data[pos:], []byte(open))
		nextClose := bytes.Index(data[pos:], []byte(closeTag))
		switch {
		case nextClose < 0:
			return "", 0, false
		case nextOpen >= 0 && nextOpen < nextClose:
			// A nested same-name element (self-closing ones do not
			// change the depth).
			nestedEnd := bytes.IndexByte(data[pos+nextOpen:], '>')
			if nestedEnd < 0 {
				return "", 0, false
			}
			if data[pos+nextOpen+nestedEnd-1] != '/' {
				depth++
			}
			pos += nextOpen + nestedEnd + 1
		default:
			depth--
			end := pos + nextClose + len(closeTag)
			if depth == 0 {
				return string(data[:end]), end, true
			}
			pos = end
		}
	}
	return "", 0, false
}

// c2paElementHasPrivateFields reports whether a C2PA element carries
// location or device-identity fields that must not be republished.
func c2paElementHasPrivateFields(element string) bool {
	lower := strings.ToLower(element)
	for _, field := range []string{"gps", "serialnumber", "imageuniqueid", "ownername"} {
		if strings.Contains(lower, field) {
			return true
		}
	}
	return false
}

// xmlText escapes s for XML text or attribute content.
func xmlText(s string) string {
	var buf bytes.Buffer
	_ = xml.EscapeText(&buf, []byte(s))
	return buf.String()
}

// ensureVP8XXMP makes the container's VP8X declaration agree with its
// chunks: the XMP feature bit is set when hasXMP, cleared otherwise,
// and a VP8X chunk is inserted (canvas size from the frame) when an
// XMP chunk is appended to a simple-format file that has none. The
// RIFF size is fixed when a chunk is inserted.
func ensureVP8XXMP(data []byte, hasXMP bool) []byte {
	riffEnd := min(8+int(binary.LittleEndian.Uint32(data[4:8])), len(data))
	vp8xPayload := -1
	hasAlpha := false
	for offset := 12; offset+8 <= riffEnd; {
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		end := offset + 8 + size
		if end > riffEnd {
			break
		}
		switch string(data[offset : offset+4]) {
		case "VP8X":
			vp8xPayload = offset + 8
		case "ALPH":
			hasAlpha = true
		}
		offset = end + size%2
	}
	if vp8xPayload >= 0 {
		if hasXMP {
			data[vp8xPayload] |= vp8xXMPFlag
		} else {
			data[vp8xPayload] &^= vp8xXMPFlag
		}
		return data
	}
	if !hasXMP {
		return data
	}
	cfg, err := ximagewebp.DecodeConfig(bytes.NewReader(data))
	if err != nil || cfg.Width <= 0 || cfg.Height <= 0 {
		return data
	}
	flags := byte(vp8xXMPFlag)
	if hasAlpha {
		flags |= vp8xAlphaFlag
	}
	payload := make([]byte, 10)
	payload[0] = flags
	put24 := func(at int, v int) {
		payload[at] = byte(v)
		payload[at+1] = byte(v >> 8)
		payload[at+2] = byte(v >> 16)
	}
	put24(4, cfg.Width-1)
	put24(7, cfg.Height-1)
	chunk := append([]byte("VP8X"), 10, 0, 0, 0)
	chunk = append(chunk, payload...)
	out := append([]byte(nil), data[:12]...)
	out = append(out, chunk...)
	out = append(out, data[12:]...)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// extractXMP returns the first XMP packet embedded in data (WebP "XMP "
// chunk, PNG text chunk, or JPEG APP1 segment), or nil when the format
// carries none. Malformed containers yield nil rather than an error:
// provenance preservation is best-effort and must never fail processing.
func extractXMP(data []byte) []byte {
	switch {
	case len(data) >= 12 && isWebP(data):
		return extractWebPXMP(data)
	case len(data) >= 8 && string(data[:8]) == "\x89PNG\r\n\x1a\n":
		return extractPNGXMP(data)
	case len(data) >= 2 && data[0] == 0xFF && data[1] == 0xD8:
		return extractJPEGXMP(data)
	default:
		return nil
	}
}

// extractWebPXMP walks a WebP RIFF container for its XMP chunk.
func extractWebPXMP(data []byte) []byte {
	riffEnd := min(8+int(binary.LittleEndian.Uint32(data[4:8])), len(data))
	offset := 12
	for offset+8 <= riffEnd {
		size := int(binary.LittleEndian.Uint32(data[offset+4 : offset+8]))
		start := offset + 8
		end := start + size
		if end > riffEnd {
			break
		}
		if string(data[offset:offset+4]) == "XMP " {
			return append([]byte(nil), data[start:end]...)
		}
		offset = end + size%2
	}
	return nil
}

// extractPNGXMP walks PNG chunks for an XML:com.adobe.xmp text chunk
// (tEXt, iTXt either compression state, or zTXt).
func extractPNGXMP(data []byte) []byte {
	offset := 8
	for offset+8 <= len(data) {
		size := int(binary.BigEndian.Uint32(data[offset : offset+4]))
		typ := string(data[offset+4 : offset+8])
		start := offset + 8
		end := start + size
		if end > len(data) {
			break
		}
		payload := data[start:end]
		switch typ {
		case "tEXt":
			if keyword, text, ok := bytes.Cut(payload, []byte{0}); ok && string(keyword) == pngXMPKeyword {
				return append([]byte(nil), text...)
			}
		case "zTXt":
			if keyword, rest, ok := bytes.Cut(payload, []byte{0}); ok && string(keyword) == pngXMPKeyword && len(rest) > 1 {
				return inflateZlib(rest[1:])
			}
		case "iTXt":
			if xmp, ok := pngITXtValue(payload); ok {
				return xmp
			}
		}
		if typ == "IEND" {
			break
		}
		offset = end + 4
	}
	return nil
}

// pngITXtValue reads the text of an iTXt chunk whose keyword is the XMP
// keyword: keyword NUL, compression flag, compression method, language
// NUL, translated keyword NUL, then the (maybe zlib-compressed) text.
func pngITXtValue(payload []byte) ([]byte, bool) {
	keyword, rest, ok := bytes.Cut(payload, []byte{0})
	if !ok || string(keyword) != pngXMPKeyword || len(rest) < 2 {
		return nil, false
	}
	compressed := rest[0] == 1
	rest = rest[2:]
	if _, afterLang, ok := bytes.Cut(rest, []byte{0}); ok {
		if _, text, ok := bytes.Cut(afterLang, []byte{0}); ok {
			rest = text
		} else {
			return nil, false
		}
	} else {
		return nil, false
	}
	if compressed {
		return inflateZlib(rest), true
	}
	return append([]byte(nil), rest...), true
}

// inflateZlib decompresses one zlib stream, capped so a crafted text
// chunk cannot expand without bound. A failure yields nil.
func inflateZlib(data []byte) []byte {
	reader, err := zlib.NewReader(bytes.NewReader(data))
	if err != nil {
		return nil
	}
	defer func() { _ = reader.Close() }()
	out, err := io.ReadAll(io.LimitReader(reader, 1<<20))
	if err != nil {
		return nil
	}
	return out
}

// extractJPEGXMP scans JPEG marker segments for the APP1 segment whose
// payload starts with the XMP namespace header. The scan stops at the
// start of scan, where entropy-coded data begins.
func extractJPEGXMP(data []byte) []byte {
	offset := 2
	for offset+4 <= len(data) {
		if data[offset] != 0xFF {
			break
		}
		marker := data[offset+1]
		if marker == 0xDA || marker == 0xD9 {
			break
		}
		if marker == 0x01 || (marker >= 0xD0 && marker <= 0xD7) {
			offset += 2
			continue
		}
		segLen := int(binary.BigEndian.Uint16(data[offset+2 : offset+4]))
		if segLen < 2 {
			break
		}
		start := offset + 4
		end := offset + 2 + segLen
		if end > len(data) {
			break
		}
		if marker == 0xE1 && bytes.HasPrefix(data[start:end], jpegXMPNamespace) {
			return append([]byte(nil), data[start+len(jpegXMPNamespace):end]...)
		}
		offset = end
	}
	return nil
}

// appendXMPChunk appends xmp to a WebP container as an "XMP " chunk
// (after the frame chunks, where the WebP metadata rules put it) and
// fixes the RIFF size. A container that already carries an XMP chunk
// is returned unchanged, as is any non-WebP input.
func appendXMPChunk(webpData, xmp []byte) []byte {
	if len(xmp) == 0 || len(webpData) < 12 || !isWebP(webpData) {
		return webpData
	}
	if extractWebPXMP(webpData) != nil {
		return webpData
	}
	out := append([]byte(nil), webpData...)
	out = append(out, "XMP "...)
	var size [4]byte
	binary.LittleEndian.PutUint32(size[:], uint32(len(xmp)))
	out = append(out, size[:]...)
	out = append(out, xmp...)
	if len(xmp)%2 == 1 {
		out = append(out, 0)
	}
	out = ensureVP8XXMP(out, true)
	binary.LittleEndian.PutUint32(out[4:8], uint32(len(out)-8))
	return out
}

// provenanceXMP returns data's provenance packet rebuilt from only
// its provenance nodes (see sanitizeProvenancePacket), or nil when the
// source carries none.
func provenanceXMP(data []byte) []byte {
	return sanitizeProvenancePacket(extractXMP(data))
}

// provenanceXMPFromSeeker replays a seekable reader to extract a
// provenance-carrying XMP packet, then rewinds it for decoding. Every
// failure yields nil (no packet carried): provenance preservation is
// best-effort and never fails the conversion it rides along with. The
// caller must have probed the reader already (the packet read starts
// wherever the probe left it — the seek fixes that).
func provenanceXMPFromSeeker(r io.Reader) []byte {
	seeker, ok := r.(io.Seeker)
	if !ok {
		return nil
	}
	if _, err := seeker.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	data, err := io.ReadAll(r)
	if err != nil {
		return nil
	}
	if _, err := seeker.Seek(0, io.SeekStart); err != nil {
		return nil
	}
	return provenanceXMP(data)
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
// passed through (metadata chunks stripped except a provenance XMP packet,
// still frames validated — no re-encode, no generation loss); every other
// registered format is decoded and re-encoded as WebP at Quality 80 /
// Method 4, carrying a provenance XMP packet (the mark on AI-generated
// images) onto the output.
func (p *Processor) ConvertToWebP(reader io.Reader) ([]byte, *ImageMetadata, error) {
	// Buffer the input once: the WebP passthrough sanitizes the bytes,
	// the re-encode carries a provenance XMP packet (the mark on
	// AI-generated images) from them, and decodeImage re-probes the
	// pixel budget from the buffer before decoding — no rewinds, so
	// non-seeker readers convert too. Uploads reaching this processor
	// are already size-capped by the handlers.
	data, err := io.ReadAll(reader)
	if err != nil {
		return nil, nil, err
	}

	if isWebP(data) {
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

	xmp := provenanceXMP(data)
	img, err := decodeImage(bytes.NewReader(data))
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

	return appendXMPChunk(buf.Bytes(), xmp), metadata, nil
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
// A provenance XMP packet on the source (the mark on AI-generated
// images) is carried onto the variant when the reader can be replayed.
func (p *Processor) Resize(reader io.Reader, maxWidth int) ([]byte, *ImageMetadata, error) {
	img, err := decodeImage(reader)
	if err != nil {
		return nil, nil, err
	}
	xmp := provenanceXMPFromSeeker(reader)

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

		return appendXMPChunk(buf.Bytes(), xmp), metadata, nil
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

	return appendXMPChunk(buf.Bytes(), xmp), metadata, nil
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

	return appendXMPChunk(buf.Bytes(), provenanceXMP(data)), nil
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

	return appendXMPChunk(buf.Bytes(), provenanceXMP(data)), nil
}

// CropToOpenGraph center-crops image data to the Open Graph aspect ratio and
// resizes it to exactly OGImageWidth x OGImageHeight, returning WebP bytes.
func (p *Processor) CropToOpenGraph(data []byte) ([]byte, error) {
	return p.CropAndResize(data, OGImageWidth, OGImageHeight)
}

// StampProvenance marks WebP bytes as AI-generated under AI Act
// Article 50: when the bytes carry no provenance packet (the common
// case — provider output arrives without a usable XMP packet), it
// appends this server's own minimal DigitalSourceType packet. Bytes
// already carrying a provenance packet keep theirs untouched.
func (p *Processor) StampProvenance(webpData []byte) []byte {
	if provenanceXMP(webpData) != nil {
		return webpData
	}
	return appendXMPChunk(webpData, []byte(generatedProvenancePacket))
}

// NewProcessor creates a new image processor
func NewProcessor() *Processor {
	return &Processor{}
}
