package store_test

import (
	"archive/zip"
	"bytes"
	"context"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/aristorinjuang/lesstruct/modules/themegen/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func revisedTheme(content string) themegendomain.Theme {
	return themegendomain.NewTheme("candle-shop", themegendomain.EditionBlog, map[string]string{
		"static/base.css": content,
	}, "")
}

func TestStoreRevise(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, s *store.Store)
		run     func(t *testing.T, s *store.Store)
		install bool
	}{
		{
			name:    "success - revise snapshots bumps and restores",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				ctx := context.Background()
				revision, err := s.Revise(ctx, revisedTheme(":root{--color-accent:red}"), []string{"amber accents"})
				require.NoError(t, err)
				assert.Equal(t, 2, revision.Number)
				assert.Equal(t, []string{"amber accents"}, revision.Feedback)

				listed, err := s.List(ctx)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.Equal(t, 2, listed[0].Revision)
				assert.False(t, listed[0].RevisedAt.IsZero())

				got, err := s.Get(ctx, "candle-shop")
				require.NoError(t, err)
				assert.Contains(t, got.Files["static/base.css"], "--color-accent:red")
				assert.Equal(t, 2, got.Revision)

				revisions, err := s.Revisions(ctx, "candle-shop")
				require.NoError(t, err)
				require.Len(t, revisions, 1)
				assert.Equal(t, 1, revisions[0].Number)

				payload, err := s.Zip(ctx, "candle-shop")
				require.NoError(t, err)
				assertZipContains(t, payload, "candle-shop/static/base.css", "--color-accent:red")

				restored, err := s.RestoreRevision(ctx, "candle-shop", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, restored.Number)
				got, err = s.Get(ctx, "candle-shop")
				require.NoError(t, err)
				assert.Equal(t, ":root{--color-bg:#fff}", got.Files["static/base.css"])
			},
		},
		{
			name: "error - revise unknown theme",
			run: func(t *testing.T, s *store.Store) {
				_, err := s.Revise(context.Background(), revisedTheme(":root{}"), []string{"x"})
				require.ErrorIs(t, err, themegendomain.ErrThemeNotFound)
			},
		},
		{
			name:    "error - restore unknown revision",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				_, err := s.RestoreRevision(context.Background(), "candle-shop", 9)
				require.ErrorIs(t, err, themegendomain.ErrRevisionNotFound)
			},
		},
		{
			name:    "success - eleventh revision drops the first snapshot",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				ctx := context.Background()
				for i := range 11 {
					_, err := s.Revise(ctx, revisedTheme(":root{--rev:"+strconv.Itoa(i)+"}"), []string{"step"})
					require.NoError(t, err)
				}
				revisions, err := s.Revisions(ctx, "candle-shop")
				require.NoError(t, err)
				require.Len(t, revisions, 10)
				assert.Equal(t, 2, revisions[0].Number)
				listed, err := s.List(ctx)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.Equal(t, "candle-shop", listed[0].Name)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := store.NewStore(t.TempDir(), nil, nil)
			if tt.setup != nil {
				tt.setup(t, s)
			} else if tt.install {
				require.NoError(t, s.Install(context.Background(), revisedTheme(":root{--color-bg:#fff}")))
			}
			tt.run(t, s)
		})
	}
}

func assertZipContains(t *testing.T, payload []byte, name, contains string) {
	t.Helper()
	reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
	require.NoError(t, err)
	for _, file := range reader.File {
		if file.Name != name {
			continue
		}
		opened, err := file.Open()
		require.NoError(t, err)
		defer func() { _ = opened.Close() }()
		content, err := io.ReadAll(opened)
		require.NoError(t, err)
		assert.Contains(t, string(content), contains)
		return
	}
	t.Errorf("zip entry %q not found", name)
}

func TestStoreReviseLiveThemeRefused(t *testing.T) {
	tests := []struct {
		name    string
		guarded func(root string) *store.Store
	}{
		{
			name: "error - revise and restore refuse the active theme",
			guarded: func(root string) *store.Store {
				return store.NewStore(root, func() string { return "candle-shop" }, nil)
			},
		},
		{
			name: "error - revise and restore refuse the THEME_DIR target",
			guarded: func(root string) *store.Store {
				return store.NewStore(root, nil, func() string { return filepath.Join(root, "candle-shop") })
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			plain := store.NewStore(root, nil, nil)
			require.NoError(t, plain.Install(ctx, revisedTheme(":root{--color-bg:#fff}")))
			_, err := plain.Revise(ctx, revisedTheme(":root{--color-accent:red}"), []string{"amber"})
			require.NoError(t, err)

			s := tt.guarded(root)
			_, err = s.Revise(ctx, revisedTheme(":root{--color-accent:blue}"), []string{"blue"})
			require.ErrorIs(t, err, themegendomain.ErrThemeActive)
			_, err = s.RestoreRevision(ctx, "candle-shop", 1)
			require.ErrorIs(t, err, themegendomain.ErrThemeActive)

			got, err := plain.Get(ctx, "candle-shop")
			require.NoError(t, err)
			assert.Equal(t, 2, got.Revision)
			assert.Contains(t, got.Files["static/base.css"], "--color-accent:red")
		})
	}
}

func TestStoreReviseConcurrent(t *testing.T) {
	tests := []struct {
		name    string
		workers int
	}{
		{
			name:    "success - concurrent revises serialize with distinct revisions",
			workers: 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := store.NewStore(t.TempDir(), nil, nil)
			require.NoError(t, s.Install(ctx, revisedTheme(":root{--color-bg:#fff}")))

			var wg sync.WaitGroup
			numbers := make(chan int, tt.workers)
			errs := make(chan error, tt.workers)
			for i := range tt.workers {
				wg.Go(func() {
					revision, err := s.Revise(ctx, revisedTheme(":root{--rev:"+strconv.Itoa(i)+"}"), []string{"step"})
					if err != nil {
						errs <- err
						return
					}
					numbers <- revision.Number
				})
			}
			wg.Wait()
			close(numbers)
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
			seen := map[int]bool{}
			for number := range numbers {
				seen[number] = true
			}
			for revision := 2; revision <= tt.workers+1; revision++ {
				assert.True(t, seen[revision], "revision %d issued exactly once", revision)
			}

			listed, err := s.List(ctx)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, tt.workers+1, listed[0].Revision)
			revisions, err := s.Revisions(ctx, "candle-shop")
			require.NoError(t, err)
			assert.Len(t, revisions, tt.workers)
		})
	}
}

func TestStoreInstallConcurrent(t *testing.T) {
	tests := []struct {
		name    string
		workers int
	}{
		{
			name:    "success - concurrent installs of one theme claim it once",
			workers: 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := store.NewStore(t.TempDir(), nil, nil)

			var wg sync.WaitGroup
			errs := make(chan error, tt.workers)
			for range tt.workers {
				wg.Go(func() {
					errs <- s.Install(ctx, revisedTheme(":root{--color-bg:#fff}"))
				})
			}
			wg.Wait()
			close(errs)
			installed := 0
			for err := range errs {
				if err == nil {
					installed++
					continue
				}
				assert.ErrorIs(t, err, themegendomain.ErrThemeExists)
			}
			assert.Equal(t, 1, installed)
		})
	}
}

func TestStoreReviseManualThemeSource(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - revising and restoring a manifest-less theme keeps the manual source",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			s := store.NewStore(root, nil, nil)
			require.NoError(t, os.MkdirAll(filepath.Join(root, "candle-shop", "static"), 0o755))
			require.NoError(t, os.WriteFile(filepath.Join(root, "candle-shop", "static", "base.css"), []byte(":root{--color-bg:#fff}"), 0o644))

			_, err := s.Revise(ctx, revisedTheme(":root{--color-accent:red}"), []string{"amber"})
			require.NoError(t, err)
			listed, err := s.List(ctx)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, store.SourceManual, listed[0].Source)

			_, err = s.RestoreRevision(ctx, "candle-shop", 1)
			require.NoError(t, err)
			listed, err = s.List(ctx)
			require.NoError(t, err)
			require.Len(t, listed, 1)
			assert.Equal(t, store.SourceManual, listed[0].Source)
			got, err := s.Get(ctx, "candle-shop")
			require.NoError(t, err)
			assert.Equal(t, ":root{--color-bg:#fff}", got.Files["static/base.css"])
		})
	}
}

func TestStoreReviseDirPerms(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - revised and restored theme dirs are 0755",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			s := store.NewStore(root, nil, nil)
			require.NoError(t, s.Install(ctx, revisedTheme(":root{--color-bg:#fff}")))

			_, err := s.Revise(ctx, revisedTheme(":root{--color-accent:red}"), []string{"amber"})
			require.NoError(t, err)
			info, err := os.Stat(filepath.Join(root, "candle-shop"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())

			_, err = s.RestoreRevision(ctx, "candle-shop", 1)
			require.NoError(t, err)
			info, err = os.Stat(filepath.Join(root, "candle-shop"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
		})
	}
}

func TestStoreReadsDuringRevise(t *testing.T) {
	tests := []struct {
		name    string
		workers int
	}{
		{
			name:    "success - reads during revision swaps never answer not-found",
			workers: 4,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := store.NewStore(t.TempDir(), nil, nil)
			require.NoError(t, s.Install(ctx, revisedTheme(":root{--color-bg:#fff}")))

			var wg sync.WaitGroup
			errs := make(chan error, 4096)
			wg.Go(func() {
				for i := range 25 {
					if _, err := s.Revise(ctx, revisedTheme(":root{--rev:"+strconv.Itoa(i)+"}"), []string{"step"}); err != nil {
						errs <- err
						return
					}
				}
			})
			for range tt.workers {
				wg.Go(func() {
					for range 25 {
						if _, err := s.Get(ctx, "candle-shop"); err != nil {
							errs <- err
						}
						if _, err := s.List(ctx); err != nil {
							errs <- err
						}
						if _, err := s.Zip(ctx, "candle-shop"); err != nil {
							errs <- err
						}
					}
				})
			}
			wg.Wait()
			close(errs)
			for err := range errs {
				require.NoError(t, err)
			}
		})
	}
}
