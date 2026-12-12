package cmd

import (
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/aristorinjuang/lesstruct/pkg/apiv1"
	"github.com/spf13/cobra"
)

// mediaVariant is the cmd-layer projection of a single thumbnail variant — it
// keeps only the URL and pixel dimensions. The server's MediaVariant also
// carries an internal filePath the CLI never prints, which decoding drops.
type mediaVariant struct {
	URL    string `json:"url"`
	Width  int    `json:"width"`
	Height int    `json:"height"`
}

// mediaSummary is the cmd-layer projection of a media item — it mirrors the
// server's MediaProjection field set, so decoding a server envelope into it
// drops unknown fields silently. Used by the text output of get/list.
type mediaSummary struct {
	ID        int                     `json:"id"`
	Filename  string                  `json:"filename"`
	MimeType  string                  `json:"mimeType"`
	FileSize  int64                   `json:"fileSize"`
	URL       string                  `json:"url"`
	AltText   string                  `json:"altText"`
	Width     int                     `json:"width"`
	Height    int                     `json:"height"`
	IsWebP    bool                    `json:"isWebp"`
	Hash      string                  `json:"hash"`
	Variants  map[string]mediaVariant `json:"variants,omitempty"`
	UpdatedAt string                  `json:"updatedAt,omitempty"`
}

// newMediaCmd builds the `media` command tree. The persistent-flag pointers
// (apiKey/baseURL/output) are captured by each subcommand's RunE so it reads
// the parsed values at execution time.
func newMediaCmd(apiKey, baseURL, output *string) *cobra.Command {
	media := &cobra.Command{
		Use:           "media",
		Short:         "Manage media over /api/v1/media",
		SilenceUsage:  true,
		SilenceErrors: true,
	}

	var file, altText, metadata string
	upload := &cobra.Command{
		Use:   "upload",
		Short: "Upload a media file",
		Long: "Upload a media file to /api/v1/media as multipart/form-data. " +
			"Reads the file from --file <path>, optionally sending --alt-text " +
			"(built into {\"altText\":\"...\"}) or --metadata <raw JSON> (escape hatch). " +
			"--metadata values may be strings, numbers, booleans, or objects " +
			"(passed through as typed JSON); the server persists only altText today. " +
			"--alt-text and --metadata are mutually exclusive. Uploads deduplicate " +
			"by content hash: re-uploading identical bytes answers 409 CONFLICT " +
			"(\"media already exists\") instead of storing a second copy. " +
			"Requires a role with the media capability (403 otherwise).",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaUpload(cmd, args, mediaUploadOptions{
				apiKey:   *apiKey,
				baseURL:  *baseURL,
				output:   *output,
				file:     file,
				altText:  altText,
				metadata: metadata,
			})
		},
	}
	upload.Flags().StringVar(
		&file,
		"file",
		"",
		"path to the file to upload (required)",
	)
	upload.Flags().StringVar(
		&altText,
		"alt-text",
		"",
		"alt text for accessibility (built into {\"altText\":\"...\"})",
	)
	upload.Flags().StringVar(
		&metadata,
		"metadata",
		"",
		"raw JSON metadata; values may be typed (string/number/bool/object). Server persists only altText. Mutually exclusive with --alt-text",
	)

	var listLimit int
	var listCursor string
	listCmd := &cobra.Command{
		Use:           "list",
		Short:         "List media (paginated)",
		Long:          "List the caller's own media via GET /api/v1/media?limit=&cursor=. --limit defaults to 0 (server's default).",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaList(cmd, args, mediaListOptions{
				apiKey:  *apiKey,
				baseURL: *baseURL,
				output:  *output,
				limit:   listLimit,
				cursor:  listCursor,
			})
		},
	}
	listCmd.Flags().IntVar(
		&listLimit,
		"limit",
		0,
		"page size (0 = server default)",
	)
	listCmd.Flags().StringVar(
		&listCursor,
		"cursor",
		"",
		"opaque cursor returned by a previous list call",
	)

	getCmd := &cobra.Command{
		Use:           "get <id>",
		Short:         "Get a single media item by id",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaGet(cmd, args, mediaReadOptions{
				apiKey:  *apiKey,
				baseURL: *baseURL,
				output:  *output,
			})
		},
	}

	deleteCmd := &cobra.Command{
		Use:           "delete <id>",
		Short:         "Delete a media item by id",
		Long:          "Delete a media item via DELETE /api/v1/media/{id}. Owners may delete their own media; deleting another user's media requires the Admin role (403 FORBIDDEN, non-owner 404 with no existence disclosure).",
		Args:          cobra.ExactArgs(1),
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaDelete(cmd, args, mediaReadOptions{
				apiKey:  *apiKey,
				baseURL: *baseURL,
				output:  *output,
			})
		},
	}

	var genPrompt, genRatio, genSize string
	var genOG bool
	var genReferences []string
	var genReferenceIDs []int
	generateCmd := &cobra.Command{
		Use:   "generate",
		Short: "Generate an image with AI",
		Long: "Generate an image via POST /api/v1/media/generate and store it in the media library. " +
			"--prompt is required. Pick one size: --ratio <W:H> (e.g. 16:9), --size <WxH> " +
			"(exact pixels, e.g. 800x400), or --og (exact 1200x630 Open Graph). " +
			"--reference <path> adds a reference image file (repeatable, up to 3 total); " +
			"--reference-id <id> reuses an existing library image as a reference (repeatable). " +
			"Generation can take up to two minutes. Requires a role with the media capability (403 otherwise) " +
			"and AI image generation configured on the server (503 otherwise).",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaGenerate(cmd, args, mediaGenerateOptions{
				apiKey:       *apiKey,
				baseURL:      *baseURL,
				output:       *output,
				prompt:       genPrompt,
				ratio:        genRatio,
				size:         genSize,
				og:           genOG,
				references:   genReferences,
				referenceIDs: genReferenceIDs,
			})
		},
	}
	generateCmd.Flags().StringVar(
		&genPrompt,
		"prompt",
		"",
		"image description prompt (required)",
	)
	generateCmd.Flags().StringVar(
		&genRatio,
		"ratio",
		"",
		"aspect ratio preset, e.g. 1:1, 16:9, 4:3, 3:2, 3:4, 4:5, 9:16 (mutually exclusive with --size and --og)",
	)
	generateCmd.Flags().StringVar(
		&genSize,
		"size",
		"",
		"exact pixel size WxH, e.g. 800x400 (mutually exclusive with --ratio and --og)",
	)
	generateCmd.Flags().BoolVar(
		&genOG,
		"og",
		false,
		"exact 1200x630 Open Graph image (mutually exclusive with --ratio and --size)",
	)
	generateCmd.Flags().StringArrayVar(
		&genReferences,
		"reference",
		nil,
		"reference image file to guide generation (repeatable, up to 3 total references)",
	)
	generateCmd.Flags().IntSliceVar(
		&genReferenceIDs,
		"reference-id",
		nil,
		"existing media id to reuse as a reference image (repeatable, up to 3 total references)",
	)

	reencodeCmd := &cobra.Command{
		Use:   "reencode",
		Short: "Re-encode the media library in place (one-time)",
		Long: "Rewrite every stored original and variant in place at identical dimensions " +
			"via POST /api/v1/media/reencode (already-WebP files pass through sanitize-only; " +
			"other formats transcode at Quality 80). Same filenames, URLs, and " +
			"dimensions — only the stored bytes shrink. Admin only (403 otherwise). " +
			"One-time, operator-triggered use: lossy re-runs lose quality, so it never runs automatically. " +
			"The run rewrites every stored file server-side and may take several minutes; " +
			"Ctrl+C cancels it. If a reverse proxy fronts the server, a public URL may still " +
			"time out at the proxy — run against the server host itself in that case.",
		Args:          cobra.NoArgs,
		SilenceUsage:  true,
		SilenceErrors: true,
		RunE: func(cmd *cobra.Command, args []string) error {
			return runMediaReencode(cmd, args, mediaReadOptions{
				apiKey:  *apiKey,
				baseURL: *baseURL,
				output:  *output,
			})
		},
	}

	media.AddCommand(upload)
	media.AddCommand(listCmd)
	media.AddCommand(getCmd)
	media.AddCommand(deleteCmd)
	media.AddCommand(generateCmd)
	media.AddCommand(reencodeCmd)
	return media
}

// mediaUploadOptions bundles the resolved flag values for runMediaUpload.
type mediaUploadOptions struct {
	apiKey   string
	baseURL  string
	output   string
	file     string
	altText  string
	metadata string
}

// mediaReadOptions bundles the resolved flag values for runMediaGet.
type mediaReadOptions struct {
	apiKey  string
	baseURL string
	output  string
}

// mediaListOptions bundles the resolved flag values for runMediaList.
type mediaListOptions struct {
	apiKey  string
	baseURL string
	output  string
	limit   int
	cursor  string
}

// runMediaUpload implements `lesstruct-cli media upload`.
func runMediaUpload(cmd *cobra.Command, args []string, opts mediaUploadOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}

	if opts.file == "" {
		return &exitError{
			code: client.ExitUsage,
			msg:  "lesstruct-cli: --file is required",
		}
	}
	if opts.altText != "" && opts.metadata != "" {
		return &exitError{
			code: client.ExitValidation,
			msg:  "lesstruct-cli: use --alt-text OR --metadata, not both",
		}
	}

	// Open the file before credentials so a missing file surfaces as a
	// validation error, not a network/credential error. Reject directories
	// (and symlinks to directories) early with a clear message rather than
	// failing deep inside the multipart writer with a confusing "copy file
	// bytes" error.
	fileInfo, err := os.Stat(opts.file)
	if err != nil {
		return &exitError{
			code: client.ExitValidation,
			msg:  fmt.Sprintf("lesstruct-cli: read --file %q: %s", opts.file, err),
		}
	}
	if fileInfo.IsDir() {
		return &exitError{
			code: client.ExitValidation,
			msg:  fmt.Sprintf("lesstruct-cli: --file %q is a directory", opts.file),
		}
	}
	f, err := os.Open(opts.file)
	if err != nil {
		return &exitError{
			code: client.ExitValidation,
			msg:  fmt.Sprintf("lesstruct-cli: read --file %q: %s", opts.file, err),
		}
	}
	defer func() { _ = f.Close() }()

	// Build the metadata map (or nil when no metadata is provided). When the
	// user passes --alt-text, send it as `{"altText": "..."}` even if empty
	// (so `--alt-text ""` is distinguishable from "no --alt-text"). For
	// --metadata, values are passed through as typed JSON — numbers, booleans,
	// and nested objects are all accepted. Note the server's `MediaMetadata`
	// persists only `altText` today, so non-altText keys are ignored server-side
	// until a metadata store is added; the client no longer rejects them.
	var meta map[string]any
	switch {
	case opts.altText != "" || cmd.Flags().Changed("alt-text"):
		meta = map[string]any{"altText": opts.altText}
	case opts.metadata != "":
		if uerr := json.Unmarshal([]byte(opts.metadata), &meta); uerr != nil {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: --metadata is not valid JSON: %s", uerr),
			}
		}
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	data, meta2, err := cl.UploadMedia(
		cmd.Context(),
		client.UploadMediaRequest{
			File:     f,
			Filename: filepath.Base(opts.file),
			Metadata: meta,
		},
	)
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}
	if len(data) == 0 {
		return &exitError{
			code: client.ExitGeneric,
			msg:  "lesstruct-cli: server returned no media",
		}
	}

	return printMediaGet(cmd.OutOrStdout(), opts.output, data, meta2, "Uploaded media")
}

// runMediaGet implements `lesstruct-cli media get <id>`.
func runMediaGet(cmd *cobra.Command, args []string, opts mediaReadOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}

	id, err := parseIntID(args[0], "media")
	if err != nil {
		return err
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	data, meta, err := cl.GetMedia(cmd.Context(), id)
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}
	if len(data) == 0 {
		return &exitError{
			code: client.ExitGeneric,
			msg:  "lesstruct-cli: server returned no media",
		}
	}

	return printMediaGet(cmd.OutOrStdout(), opts.output, data, meta, "Media")
}

// runMediaDelete implements `lesstruct-cli media delete <id>`.
func runMediaDelete(cmd *cobra.Command, args []string, opts mediaReadOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}

	id, err := parseIntID(args[0], "media")
	if err != nil {
		return err
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	_, _, err = cl.DeleteMedia(cmd.Context(), id)
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}

	if opts.output == "text" {
		_, err := fmt.Fprintf(cmd.OutOrStdout(), "Deleted media #%d\n", id)
		if err != nil {
			return &exitError{code: client.ExitGeneric, msg: err.Error()}
		}
	}
	// --output json: 204 → no body. The server envelope is empty; printing
	// nothing to stdout is the honest answer. Exit 0 is the success signal.
	return nil
}

// mediaGenerateOptions bundles the resolved flag values for runMediaGenerate.
type mediaGenerateOptions struct {
	apiKey       string
	baseURL      string
	output       string
	prompt       string
	ratio        string
	size         string
	og           bool
	references   []string
	referenceIDs []int
}

// parseGenerateSize parses a --size WxH value into width and height.
func parseGenerateSize(raw string) (int, int, error) {
	widthText, heightText, found := strings.Cut(raw, "x")
	if !found {
		widthText, heightText, found = strings.Cut(raw, "X")
		if !found {
			return 0, 0, fmt.Errorf("size must look like WxH, got %q", raw)
		}
	}
	width, err := strconv.Atoi(strings.TrimSpace(widthText))
	if err != nil || width <= 0 {
		return 0, 0, fmt.Errorf("size width must be a positive integer, got %q", raw)
	}
	height, err := strconv.Atoi(strings.TrimSpace(heightText))
	if err != nil || height <= 0 {
		return 0, 0, fmt.Errorf("size height must be a positive integer, got %q", raw)
	}
	return width, height, nil
}

// runMediaGenerate implements `lesstruct-cli media generate`.
func runMediaGenerate(cmd *cobra.Command, args []string, opts mediaGenerateOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}
	if strings.TrimSpace(opts.prompt) == "" {
		return &exitError{
			code: client.ExitValidation,
			msg:  "lesstruct-cli: --prompt is required",
		}
	}

	width, height := 0, 0
	if opts.size != "" {
		parsedWidth, parsedHeight, err := parseGenerateSize(opts.size)
		if err != nil {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: --size %s", err),
			}
		}
		width, height = parsedWidth, parsedHeight
	}

	sizingModes := 0
	if opts.ratio != "" {
		sizingModes++
	}
	if opts.size != "" {
		sizingModes++
	}
	if opts.og {
		sizingModes++
	}
	if sizingModes > 1 {
		return &exitError{
			code: client.ExitValidation,
			msg:  "lesstruct-cli: use only one of --ratio, --size, or --og",
		}
	}

	if len(opts.references)+len(opts.referenceIDs) > 3 {
		return &exitError{
			code: client.ExitValidation,
			msg:  "lesstruct-cli: at most 3 reference images are allowed (--reference and --reference-id combined)",
		}
	}

	references := make([]client.GenerateMediaReference, 0, len(opts.references))
	for _, path := range opts.references {
		info, err := os.Stat(path)
		if err != nil {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: read --reference %q: %s", path, err),
			}
		}
		if info.IsDir() {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: --reference %q is a directory", path),
			}
		}
		if info.Size() > 10<<20 {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: --reference %q exceeds the 10MB limit", path),
			}
		}
		data, err := os.ReadFile(path)
		if err != nil {
			return &exitError{
				code: client.ExitValidation,
				msg:  fmt.Sprintf("lesstruct-cli: read --reference %q: %s", path, err),
			}
		}
		references = append(references, client.GenerateMediaReference{
			Filename: filepath.Base(path),
			Data:     data,
		})
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	data, meta, err := cl.GenerateMedia(cmd.Context(), client.GenerateMediaRequest{
		Prompt:            opts.prompt,
		OG:                opts.og,
		AspectRatio:       opts.ratio,
		Width:             width,
		Height:            height,
		ReferenceMediaIDs: opts.referenceIDs,
		References:        references,
	})
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}
	if len(data) == 0 {
		return &exitError{
			code: client.ExitGeneric,
			msg:  "lesstruct-cli: server returned no media",
		}
	}

	return printMediaGet(cmd.OutOrStdout(), opts.output, data, meta, "Generated media")
}

// runMediaList implements `lesstruct-cli media list`.
func runMediaList(cmd *cobra.Command, args []string, opts mediaListOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	data, meta, err := cl.ListMedia(cmd.Context(), opts.limit, opts.cursor)
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}

	return printMediaList(cmd.OutOrStdout(), opts.output, data, meta)
}

// runMediaReencode implements `lesstruct-cli media reencode`.
func runMediaReencode(cmd *cobra.Command, args []string, opts mediaReadOptions) error {
	if err := validateOutput(opts.output); err != nil {
		return err
	}

	apiKey, baseURL, err := resolveCredentials(opts.apiKey, opts.baseURL)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	cl, err := client.New(baseURL, apiKey)
	if err != nil {
		return &exitError{code: client.ExitGeneric, msg: err.Error()}
	}

	ctx, stop := signalContext(cmd.Context())
	defer stop()

	data, meta, err := cl.ReencodeMedia(ctx)
	if err != nil {
		return &exitError{code: client.ExitCode(err), msg: apiErrorMessage(err)}
	}

	return printMediaReencode(cmd.OutOrStdout(), opts.output, data, meta)
}

// printMediaGet writes a single media item to w in the requested mode. The
// `verb` parameter is "Uploaded" (for the upload command's success line) or
// "Media" (for the get command's success line) — the field set is the same
// but the leading word reflects the action.
func printMediaGet(w io.Writer, mode string, data, meta json.RawMessage, verb string) error {
	if mode == "json" {
		env := struct {
			Data json.RawMessage `json:"data,omitempty"`
			Meta json.RawMessage `json:"meta,omitempty"`
		}{Data: data, Meta: meta}
		encoded, err := json.Marshal(env)
		if err != nil {
			return fmt.Errorf("encode output: %w", err)
		}
		_, err = fmt.Fprintln(w, string(encoded))
		return err
	}

	var resp struct {
		Media mediaSummary `json:"media"`
	}
	if err := json.Unmarshal(data, &resp); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	m := resp.Media
	// Defensive: a 2xx with no/empty media is a server contract violation —
	// surface it rather than printing a bogus "Media #0" line.
	if m.ID == 0 {
		return fmt.Errorf("decode response: missing media projection")
	}
	_, err := fmt.Fprintf(
		w,
		"%s #%d %q (mime=%s, size=%d, url=%s, altText=%q)\n",
		verb,
		m.ID,
		m.Filename,
		m.MimeType,
		m.FileSize,
		m.URL,
		m.AltText,
	)
	if err != nil {
		return err
	}

	// Thumbnail variants (thumbnail/medium/large) on their own lines, sorted by
	// size key for deterministic output. Omitted entirely when the item has none
	// (non-images, or a server that did not generate variants).
	keys := make([]string, 0, len(m.Variants))
	for k := range m.Variants {
		keys = append(keys, k)
	}
	slices.Sort(keys)
	for _, k := range keys {
		v := m.Variants[k]
		if _, verr := fmt.Fprintf(w, "  variant %s: url=%s %dx%d\n", k, v.URL, v.Width, v.Height); verr != nil {
			return verr
		}
	}
	return nil
}

// printMediaList writes a media list response to w in the requested mode.
func printMediaList(w io.Writer, mode string, data, meta json.RawMessage) error {
	if mode == "json" {
		env := struct {
			Data json.RawMessage `json:"data,omitempty"`
			Meta json.RawMessage `json:"meta,omitempty"`
		}{Data: data, Meta: meta}
		encoded, err := json.Marshal(env)
		if err != nil {
			return fmt.Errorf("encode output: %w", err)
		}
		_, err = fmt.Fprintln(w, string(encoded))
		return err
	}

	var items []mediaSummary
	if err := json.Unmarshal(data, &items); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}

	var pagination struct {
		NextCursor string `json:"nextCursor"`
		HasMore    bool   `json:"hasMore"`
	}
	if len(meta) > 0 {
		var m struct {
			Pagination struct {
				NextCursor string `json:"nextCursor"`
				HasMore    bool   `json:"hasMore"`
			} `json:"pagination"`
		}
		_ = json.Unmarshal(meta, &m)
		pagination = m.Pagination
	}

	if _, err := fmt.Fprintf(
		w,
		"Found %d item(s) (hasMore=%t, nextCursor=%q)\n",
		len(items),
		pagination.HasMore,
		pagination.NextCursor,
	); err != nil {
		return err
	}
	for _, m := range items {
		if _, err := fmt.Fprintf(
			w,
			"  - #%d %q (mime=%s, size=%d, url=%s)\n",
			m.ID,
			m.Filename,
			m.MimeType,
			m.FileSize,
			m.URL,
		); err != nil {
			return err
		}
	}
	return nil
}

// printMediaReencode writes a re-encode summary to w in the requested mode.
func printMediaReencode(w io.Writer, mode string, data, meta json.RawMessage) error {
	if mode == "json" {
		env := struct {
			Data json.RawMessage `json:"data,omitempty"`
			Meta json.RawMessage `json:"meta,omitempty"`
		}{Data: data, Meta: meta}
		encoded, err := json.Marshal(env)
		if err != nil {
			return fmt.Errorf("encode output: %w", err)
		}
		_, err = fmt.Fprintln(w, string(encoded))
		return err
	}

	var summary struct {
		Processed   int   `json:"processed"`
		Skipped     int   `json:"skipped"`
		BytesBefore int64 `json:"bytesBefore"`
		BytesAfter  int64 `json:"bytesAfter"`
	}
	if err := json.Unmarshal(data, &summary); err != nil {
		return fmt.Errorf("decode response: %w", err)
	}
	saved := summary.BytesBefore - summary.BytesAfter
	_, err := fmt.Fprintf(
		w,
		"Re-encoded media: processed=%d skipped=%d bytesBefore=%d bytesAfter=%d (saved %d)\n",
		summary.Processed,
		summary.Skipped,
		summary.BytesBefore,
		summary.BytesAfter,
		saved,
	)
	return err
}
