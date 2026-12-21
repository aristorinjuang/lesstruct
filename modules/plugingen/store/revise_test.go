package store_test

import (
	"context"
	"os"
	"path/filepath"
	"strconv"
	"sync"
	"testing"

	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/aristorinjuang/lesstruct/modules/plugingen/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func revisedProject(main string) plugingendomain.Project {
	project := testProject("my-plugin")
	project.Files["main.go"] = main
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
				revision, err := s.Revise(ctx, revisedProject("package main\n// revised\nfunc main() {}"), []string{"shorter log"})
				require.NoError(t, err)
				assert.Equal(t, 2, revision.Number)
				assert.Equal(t, []string{"shorter log"}, revision.Feedback)

				listed, err := s.List(ctx)
				require.NoError(t, err)
				require.Len(t, listed, 1)
				assert.Equal(t, 2, listed[0].Revision)
				assert.False(t, listed[0].RevisedAt.IsZero())

				got, err := s.Get(ctx, "my-plugin")
				require.NoError(t, err)
				assert.Contains(t, got.Files["main.go"], "// revised")
				assert.Equal(t, 2, got.Revision)

				revisions, err := s.Revisions(ctx, "my-plugin")
				require.NoError(t, err)
				require.Len(t, revisions, 1)
				assert.Equal(t, 1, revisions[0].Number)

				payload, err := s.Zip(ctx, "my-plugin")
				require.NoError(t, err)
				assert.NotEmpty(t, payload)

				restored, err := s.RestoreRevision(ctx, "my-plugin", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, restored.Number)
				got, err = s.Get(ctx, "my-plugin")
				require.NoError(t, err)
				assert.Equal(t, "package main\nfunc main() {}", got.Files["main.go"])
			},
		},
		{
			name:    "error - revise unknown project",
			install: false,
			run: func(t *testing.T, s *store.Store) {
				_, err := s.Revise(context.Background(), revisedProject("package main\nfunc main() {}"), []string{"x"})
				require.ErrorIs(t, err, plugingendomain.ErrProjectNotFound)
			},
			wantErr: true,
		},
		{
			name:    "error - restore unknown revision",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				_, err := s.RestoreRevision(context.Background(), "my-plugin", 9)
				require.ErrorIs(t, err, plugingendomain.ErrRevisionNotFound)
			},
			wantErr: true,
		},
		{
			name:    "success - eleventh revision drops the first snapshot",
			install: true,
			run: func(t *testing.T, s *store.Store) {
				ctx := context.Background()
				for i := range 11 {
					_, err := s.Revise(ctx, revisedProject("package main\n// rev "+strconv.Itoa(i)+"\nfunc main() {}"), []string{"step"})
					require.NoError(t, err)
				}
				revisions, err := s.Revisions(ctx, "my-plugin")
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
			s := store.NewStore(t.TempDir(), "")
			if tt.install {
				require.NoError(t, s.Install(context.Background(), testProject("my-plugin")))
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
			s := store.NewStore(t.TempDir(), "")
			require.NoError(t, s.Install(ctx, testProject("my-plugin")))

			var wg sync.WaitGroup
			numbers := make(chan int, tt.workers)
			errs := make(chan error, tt.workers)
			for i := range tt.workers {
				wg.Go(func() {
					revision, err := s.Revise(ctx, revisedProject("package main\n// rev "+strconv.Itoa(i)+"\nfunc main() {}"), []string{"step"})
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
			revisions, err := s.Revisions(ctx, "my-plugin")
			require.NoError(t, err)
			assert.Len(t, revisions, tt.workers)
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
			s := store.NewStore(root, "")
			require.NoError(t, s.Install(ctx, testProject("my-plugin")))

			_, err := s.Revise(ctx, revisedProject("package main\n// revised\nfunc main() {}"), []string{"shorter log"})
			require.NoError(t, err)
			info, err := os.Stat(filepath.Join(root, "my-plugin"))
			require.NoError(t, err)
			assert.Equal(t, os.FileMode(0o755), info.Mode().Perm())

			_, err = s.RestoreRevision(ctx, "my-plugin", 1)
			require.NoError(t, err)
			info, err = os.Stat(filepath.Join(root, "my-plugin"))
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
				dir := filepath.Join(root, "my-plugin")
				require.NoError(t, os.MkdirAll(dir, 0o755))
				require.NoError(t, os.WriteFile(filepath.Join(dir, "main.go"), []byte("package main\nfunc main() {}"), 0o644))
			},
			wantMissing: true,
		},
		{
			name: "success - installed project reads as manifested",
			setup: func(t *testing.T, _ string, s *store.Store) {
				require.NoError(t, s.Install(context.Background(), testProject("my-plugin")))
			},
			wantMissing: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			root := t.TempDir()
			s := store.NewStore(root, "")
			tt.setup(t, root, s)
			got, err := s.Get(context.Background(), "my-plugin")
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
			s := store.NewStore(t.TempDir(), "")
			require.NoError(t, s.Install(ctx, testProject("my-plugin")))

			var wg sync.WaitGroup
			errs := make(chan error, 4096)
			wg.Go(func() {
				for i := range 25 {
					if _, err := s.Revise(ctx, revisedProject("package main\n// rev "+strconv.Itoa(i)+"\nfunc main() {}"), []string{"step"}); err != nil {
						errs <- err
						return
					}
				}
			})
			for range tt.workers {
				wg.Go(func() {
					for range 25 {
						if _, err := s.Get(ctx, "my-plugin"); err != nil {
							errs <- err
						}
						if _, err := s.List(ctx); err != nil {
							errs <- err
						}
						if _, err := s.Zip(ctx, "my-plugin"); err != nil {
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
