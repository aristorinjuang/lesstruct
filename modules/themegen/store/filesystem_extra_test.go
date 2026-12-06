package store_test

import (
	"archive/zip"
	"bytes"
	"context"
	"fmt"
	"os"
	"strings"
	"testing"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/modules/themegen/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestStoreInstallWithSource(t *testing.T) {
	tests := []struct {
		name       string
		source     string
		theme      func() themegendomain.Theme
		wantSource string
		wantErr    bool
		errIs      error
	}{
		{
			name:   "success - explicit upload source",
			source: "upload",
			theme: func() themegendomain.Theme {
				return themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
				}, "")
			},
			wantSource: "upload",
			wantErr:    false,
		},
		{
			name:   "success - empty defaults to generated",
			source: "",
			theme: func() themegendomain.Theme {
				return themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
				}, "")
			},
			wantSource: "generated",
			wantErr:    false,
		},
		{
			name:   "error - invalid source is rejected",
			source: "banana",
			theme: func() themegendomain.Theme {
				return themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
				}, "")
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name:   "error - duplicate install is refused",
			source: "upload",
			theme: func() themegendomain.Theme {
				return themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
				}, "")
			},
			wantErr: false,
		},
		{
			name:   "error - disallowed file is refused",
			source: "upload",
			theme: func() themegendomain.Theme {
				return themegendomain.NewTheme("midnight-serif", themegendomain.EditionBlog, map[string]string{
					"static/base.css": ":root{}",
					"evil.sh":         "x",
				}, "")
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s := store.NewStore(root, nil, nil)
			ctx := context.Background()
			theme := tt.theme()
			if tt.name == "error - duplicate install is refused" {
				require.NoError(t, s.InstallWithSource(ctx, theme, tt.source))
				err := s.InstallWithSource(ctx, theme, tt.source)
				require.Error(t, err)
				assert.ErrorIs(t, err, themegendomain.ErrThemeExists)
				return
			}
			err := s.InstallWithSource(ctx, theme, tt.source)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errIs != nil {
					assert.ErrorIs(t, err, tt.errIs)
				}
				return
			}
			require.NoError(t, err)
			listed, err := s.List(ctx)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, tt.wantSource, listed[0].Source)
		})
	}
}

func zipBytes(t *testing.T, entries map[string]string) []byte {
	t.Helper()
	var buf bytes.Buffer
	writer := zip.NewWriter(&buf)
	for name, content := range entries {
		entry, err := writer.Create(name)
		require.NoError(t, err)
		_, err = entry.Write([]byte(content))
		require.NoError(t, err)
	}
	require.NoError(t, writer.Close())
	return buf.Bytes()
}

func TestUnzip(t *testing.T) {
	tests := []struct {
		name      string
		build     func(t *testing.T) []byte
		wantFiles map[string]string
		wantErr   bool
		errIs     error
	}{
		{
			name: "success - strips single top folder",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"midnight-serif/static/base.css":  ":root{}",
					"midnight-serif/static/style.css": ".btn{}",
				})
			},
			wantFiles: map[string]string{
				"static/base.css":  ":root{}",
				"static/style.css": ".btn{}",
			},
			wantErr: false,
		},
		{
			name: "success - keeps files without top folder",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"static/base.css": ":root{}",
				})
			},
			wantFiles: map[string]string{
				"static/base.css": ":root{}",
			},
			wantErr: false,
		},
		{
			name: "success - strips reserved top when it yields css",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"templates/static/base.css": ":root{}",
				})
			},
			wantFiles: map[string]string{
				"static/base.css": ":root{}",
			},
			wantErr: false,
		},
		{
			name: "error - absolute path",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"/etc/passwd": "x",
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - windows drive path",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"C:/evil.css": "x",
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - parent traversal",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"../evil.css": "x",
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - backslash",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					`static\base.css`: ":root{}",
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - surrounding whitespace",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"static/base.css ": ":root{}",
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - duplicate after strip",
			build: func(t *testing.T) []byte {
				var buf bytes.Buffer
				writer := zip.NewWriter(&buf)
				for _, name := range []string{"a/static/base.css", "a/./static/base.css"} {
					entry, err := writer.Create(name)
					require.NoError(t, err)
					_, err = entry.Write([]byte(":root{}"))
					require.NoError(t, err)
				}
				require.NoError(t, writer.Close())
				return buf.Bytes()
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - encrypted entry",
			build: func(t *testing.T) []byte {
				var buf bytes.Buffer
				writer := zip.NewWriter(&buf)
				header := &zip.FileHeader{Name: "static/base.css", Flags: 1}
				entry, err := writer.CreateHeader(header)
				require.NoError(t, err)
				_, err = entry.Write([]byte(":root{}"))
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return buf.Bytes()
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - per-file cap",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"static/base.css": strings.Repeat("a", (512<<10)+1),
				})
			},
			wantErr: true,
			errIs:   themegendomain.ErrSizeLimitExceeded,
		},
		{
			name: "error - total cap",
			build: func(t *testing.T) []byte {
				entries := make(map[string]string, 5)
				for i := range 5 {
					entries["static/file"+string(rune('a'+i))+".css"] = strings.Repeat("a", 450<<10)
				}
				return zipBytes(t, entries)
			},
			wantErr: true,
			errIs:   themegendomain.ErrSizeLimitExceeded,
		},
		{
			name: "error - symlink entry is rejected",
			build: func(t *testing.T) []byte {
				var buf bytes.Buffer
				writer := zip.NewWriter(&buf)
				header := &zip.FileHeader{Name: "static/link.css"}
				header.SetMode(os.ModeSymlink | 0o777)
				entry, err := writer.CreateHeader(header)
				require.NoError(t, err)
				_, err = entry.Write([]byte(":root{}"))
				require.NoError(t, err)
				require.NoError(t, writer.Close())
				return buf.Bytes()
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - entry cap",
			build: func(t *testing.T) []byte {
				var buf bytes.Buffer
				writer := zip.NewWriter(&buf)
				for i := range 257 {
					entry, err := writer.Create(fmt.Sprintf("static/file%03d.css", i))
					require.NoError(t, err)
					_, err = entry.Write([]byte(":root{}"))
					require.NoError(t, err)
				}
				require.NoError(t, writer.Close())
				return buf.Bytes()
			},
			wantErr: true,
			errIs:   themegendomain.ErrSizeLimitExceeded,
		},
		{
			name: "error - mixed tops are not stripped",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{
					"a/static/base.css":      ":root{}",
					"b/templates/index.html": "x",
				})
			},
			wantFiles: map[string]string{
				"a/static/base.css":      ":root{}",
				"b/templates/index.html": "x",
			},
			wantErr: false,
		},
		{
			name: "error - empty archive",
			build: func(t *testing.T) []byte {
				return zipBytes(t, map[string]string{})
			},
			wantErr: true,
			errIs:   themegendomain.ErrPathNotAllowed,
		},
		{
			name: "error - corrupt archive",
			build: func(t *testing.T) []byte {
				return []byte("not a zip")
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			data := tt.build(t)
			files, err := store.Unzip(data)
			if tt.wantErr {
				require.Error(t, err)
				if tt.errIs != nil {
					assert.ErrorIs(t, err, tt.errIs)
				}
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantFiles, files)
		})
	}
}
