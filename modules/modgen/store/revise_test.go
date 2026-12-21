package store_test

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/aristorinjuang/lesstruct/modules/modgen/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func revisedModuleProject(readme string) modgen.Project {
	project := testModuleProject()
	project.Files["README.md"] = readme
	return project
}

func TestStoreRevise(t *testing.T) {
	tests := []struct {
		name    string
		install bool
		run     func(t *testing.T, s *store.Store)
		wantErr bool
	}{
		{
			name:    "success - revise snapshots bumps and restores",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				ctx := context.Background()
				revision, err := s.Revise(ctx, revisedModuleProject("forum revised"), []string{"health route"})
				require.NoError(t, err)
				assert.Equal(t, 2, revision.Number)
				assert.Equal(t, []string{"health route"}, revision.Feedback)

				listed, err := s.List(ctx)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.Equal(t, 2, listed[0].Revision)
				assert.False(t, listed[0].RevisedAt.IsZero())

				got, err := s.Get(ctx, "forum")
				require.NoError(t, err)
				assert.Equal(t, "forum revised", got.Files["README.md"])
				assert.Equal(t, 2, got.Revision)

				revisions, err := s.Revisions(ctx, "forum")
				require.NoError(t, err)
				require.Len(t, revisions, 1)
				assert.Equal(t, 1, revisions[0].Number)

				payload, err := s.Zip(ctx, "forum")
				require.NoError(t, err)
				assert.NotEmpty(t, payload)

				restored, err := s.RestoreRevision(ctx, "forum", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, restored.Number)
				got, err = s.Get(ctx, "forum")
				require.NoError(t, err)
				assert.Equal(t, "forum", got.Files["README.md"])
			},
		},
		{
			name:    "error - revise unknown project",
			install: false,
			run: func(t *testing.T, s *store.Store) {
				_, err := s.Revise(context.Background(), revisedModuleProject("x"), []string{"x"})
				require.ErrorIs(t, err, modgen.ErrProjectNotFound)
			},
			wantErr: true,
		},
		{
			name:    "error - restore unknown revision",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				_, err := s.RestoreRevision(context.Background(), "forum", 9)
				require.ErrorIs(t, err, modgen.ErrRevisionNotFound)
			},
			wantErr: true,
		},
		{
			name:    "success - eleventh revision drops the first snapshot",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				ctx := context.Background()
				for i := range 11 {
					_, err := s.Revise(ctx, revisedModuleProject("forum "+strconv.Itoa(i)), []string{"step"})
					require.NoError(t, err)
				}
				revisions, err := s.Revisions(ctx, "forum")
				require.NoError(t, err)
				require.Len(t, revisions, 10)
				assert.Equal(t, 2, revisions[0].Number)
				listed, err := s.List(ctx)
				require.NoError(t, err)
				require.Len(t, listed, 1)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			s := store.NewStore(t.TempDir(), "v1.6.0")
			if tt.install {
				require.NoError(t, s.Install(context.Background(), testModuleProject()))
			}
			tt.run(t, s)
		})
	}
}

func TestStoreReviseConcurrent(t *testing.T) {
	tests := []struct {
		name    string
		workers int
		wantErr bool
	}{
		{
			name:    "success - concurrent revises serialize with distinct revisions",
			workers: 8,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			s := store.NewStore(t.TempDir(), "v1.6.0")
			require.NoError(t, s.Install(ctx, testModuleProject()))

			var wg sync.WaitGroup
			numbers := make(chan int, tt.workers)
			errs := make(chan error, tt.workers)
			for i := range tt.workers {
				wg.Go(func() {
					revision, err := s.Revise(ctx, revisedModuleProject("forum "+strconv.Itoa(i)), []string{"step"})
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
			revisions, err := s.Revisions(ctx, "forum")
			require.NoError(t, err)
			assert.Len(t, revisions, tt.workers)
		})
	}
}

func TestStoreReviseStampsKernelVersion(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name: "success - revise stamps the current kernel version",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			old := store.NewStore(root, "v1.0.0")
			require.NoError(t, old.Install(ctx, testModuleProject()))

			current := store.NewStore(root, "v2.0.0")
			_, err := current.Revise(ctx, revisedModuleProject("forum revised"), []string{"health route"})
			require.NoError(t, err)

			data, err := os.ReadFile(filepath.Join(root, "forum", "project.json"))
			require.NoError(t, err)
			var manifest modgen.ProjectManifest
			require.NoError(t, json.Unmarshal(data, &manifest))
			assert.Equal(t, "v2.0.0", manifest.KernelVersion)

			payload, err := current.Zip(ctx, "forum")
			require.NoError(t, err)
			reader, err := zip.NewReader(bytes.NewReader(payload), int64(len(payload)))
			require.NoError(t, err)
			found := false
			for _, file := range reader.File {
				if file.Name != "forum/INSTALL.md" {
					continue
				}
				opened, err := file.Open()
				require.NoError(t, err)
				content, err := io.ReadAll(opened)
				_ = opened.Close()
				require.NoError(t, err)
				assert.Contains(t, string(content), "Generated against kernel v2.0.0.")
				found = true
			}
			assert.True(t, found, "INSTALL.md present in download")
		})
	}
}

func TestStoreReviseDirPerms(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - revised and restored project dirs are 0755",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			ctx := context.Background()
			root := t.TempDir()
			s := store.NewStore(root, "v1.0.0")
			require.NoError(t, s.Install(ctx, testModuleProject()))

			_, err := s.Revise(ctx, revisedModuleProject("forum revised"), []string{"health route"})
			require.NoError(t, err)
			info, err := os.Stat(filepath.Join(root, "forum"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())

			_, err = s.RestoreRevision(ctx, "forum", 1)
			require.NoError(t, err)
			info, err = os.Stat(filepath.Join(root, "forum"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())
		})
	}
}

func TestStoreGetManifestMissing(t *testing.T) {
	tests := []struct {
		name        string
		setup       func(t *testing.T, root string, s *store.Store)
		wantMissing bool
		wantErr     bool
	}{
		{
			name: "success - hand-placed dir without project.json reads as manifest-missing",
			setup: func(t *testing.T, root string, _ *store.Store) {
				dir := filepath.Join(root, "forum")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "README.md"), []byte("forum"), 0o644))
			},
			wantMissing: true,
		},
		{
			name: "success - installed project reads as manifested",
			setup: func(t *testing.T, _ string, s *store.Store) {
				require.NoError(t, s.Install(context.Background(), testModuleProject()))
			},
			wantMissing: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s := store.NewStore(root, "v1.6.0")
			tt.setup(t, root, s)
			got, err := s.Get(context.Background(), "forum")
			require.NoError(t, err)
			assert.Equal(t, tt.wantMissing, got.ManifestMissing)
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
			s := store.NewStore(t.TempDir(), "v1.6.0")
			require.NoError(t, s.Install(ctx, testModuleProject()))

			var wg sync.WaitGroup
			errs := make(chan error, 4096)
			wg.Go(func() {
				for i := range 25 {
					if _, err := s.Revise(ctx, revisedModuleProject("forum "+strconv.Itoa(i)), []string{"step"}); err != nil {
						errs <- err
						return
					}
				}
			})
			for range tt.workers {
				wg.Go(func() {
					for range 25 {
						if _, err := s.Get(ctx, "forum"); err != nil {
							errs <- err
						}
						if _, err := s.List(ctx); err != nil {
							errs <- err
						}
						if _, err := s.Zip(ctx, "forum"); err != nil {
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
