package modgen_test

import (
	"context"
	"strings"
	"testing"

	modgen "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func installedServiceProject(revision int) modgen.Project {
	project := validServiceProject()
	project.Revision = revision
	return project
}

func TestServiceRevise(t *testing.T) {
	tests := []struct {
		name       string
		feedback   []string
		gen        *fakeGeneration
		generation modgen.ModuleGenerationService
		setup      func(store *fakeStore)
		reviseName string
		wantErr    bool
		wantErrIs  error
		wantRev    int
		wantRepair int
	}{
		{
			name:       "success - installs revision+1 and returns report",
			feedback:   []string{"add a health route"},
			gen:        &fakeGeneration{revised: validServiceProject()},
			wantRev:    3,
			wantRepair: 0,
		},
		{
			name:       "success - invalid result repaired with feedback as problems",
			feedback:   []string{"add a health route"},
			gen:        &fakeGeneration{revised: invalidServiceProject(), repair: validServiceProject(), repairSet: true},
			wantRev:    3,
			wantRepair: 1,
		},
		{
			name:      "error - empty feedback",
			feedback:  nil,
			gen:       &fakeGeneration{revised: validServiceProject()},
			wantErr:   true,
			wantErrIs: modgen.ErrInvalidFeedback,
		},
		{
			name:      "error - too many feedback items",
			feedback:  feedbackList(21),
			gen:       &fakeGeneration{revised: validServiceProject()},
			wantErr:   true,
			wantErrIs: modgen.ErrInvalidFeedback,
		},
		{
			name:      "error - feedback item too long",
			feedback:  []string{strings.Repeat("x", 501)},
			gen:       &fakeGeneration{revised: validServiceProject()},
			wantErr:   true,
			wantErrIs: modgen.ErrInvalidFeedback,
		},
		{
			name:      "error - no model configured",
			feedback:  []string{"health route"},
			wantErr:   true,
			wantErrIs: modgen.ErrGenerationUnavailable,
		},
		{
			name:      "error - model fails",
			feedback:  []string{"health route"},
			gen:       &fakeGeneration{reviseErr: assert.AnError},
			wantErr:   true,
			wantErrIs: assert.AnError,
		},
		{
			name:       "error - unknown name",
			feedback:   []string{"health route"},
			gen:        &fakeGeneration{revised: validServiceProject()},
			setup:      func(store *fakeStore) {},
			reviseName: "missingmod",
			wantErr:    true,
			wantErrIs:  modgen.ErrProjectNotFound,
		},
		{
			name:     "error - manifest-less project refuses before the model call",
			feedback: []string{"health route"},
			gen:      &fakeGeneration{revised: validServiceProject()},
			setup: func(store *fakeStore) {
				previous := installedServiceProject(2)
				previous.ManifestMissing = true
				store.projects["forum"] = previous
			},
			wantErr:   true,
			wantErrIs: modgen.ErrProjectNotGenerated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			if tt.setup != nil {
				tt.setup(store)
			} else {
				store.projects["forum"] = installedServiceProject(2)
			}
			name := tt.reviseName
			if name == "" {
				name = "forum"
			}
			generation := tt.generation
			if generation == nil && tt.gen != nil {
				generation = tt.gen
			}
			svc := modgen.NewService(generation, modgen.NewValidator(), store, nil)
			project, report, revision, err := svc.Revise(context.Background(), name, tt.feedback)
			if tt.wantErr {
				require.ErrorIs(t, err, tt.wantErrIs)
				return
			}
			require.NoError(t, err)
			assert.True(t, report.Valid)
			assert.Equal(t, tt.wantRev, revision.Number)
			assert.Equal(t, tt.wantRev, project.Revision)
			assert.Equal(t, tt.wantRepair, tt.gen.calls)
			if tt.gen.calls > 0 {
				assert.Contains(t, tt.gen.problems, "add a health route")
			}
		})
	}
}

func feedbackList(count int) []string {
	items := make([]string, count)
	for i := range items {
		items[i] = "change"
	}
	return items
}

func TestServiceReviseSurfacesChanged(t *testing.T) {
	added := validServiceProject()
	added.Surfaces = []string{"routes", "admin"}
	changed := validServiceProject()
	changed.Surfaces = []string{"migrations"}
	addedBroken := modgen.NewProject("forum", []string{"routes", "admin"}, map[string]string{
		"go.mod":    reportGoMod,
		"module.go": "package forum\nfunc Broken( {",
		"README.md": "forum",
	}, "R.")
	reordered := validServiceProject()
	reordered.Surfaces = []string{"migrations", "routes"}

	tests := []struct {
		name         string
		revised      modgen.Project
		repair       modgen.Project
		repairSet    bool
		setup        func(store *fakeStore)
		wantErr      bool
		wantErrIs    error
		wantRepair   int
		wantProblem  string
		wantSurfaces []string
	}{
		{
			name:         "error - added surfaces refuse before repair spend and keep the previous surfaces",
			revised:      added,
			repair:       validServiceProject(),
			repairSet:    true,
			wantErr:      true,
			wantErrIs:    modgen.ErrReviseSurfacesChanged,
			wantRepair:   0,
			wantSurfaces: []string{"routes"},
		},
		{
			name:         "error - changed surfaces refuse before repair spend and keep the previous surfaces",
			revised:      changed,
			repair:       validServiceProject(),
			repairSet:    true,
			wantErr:      true,
			wantErrIs:    modgen.ErrReviseSurfacesChanged,
			wantRepair:   0,
			wantSurfaces: []string{"routes"},
		},
		{
			name:         "success - surfaces changed alongside broken code are repaired to the previous surfaces",
			revised:      addedBroken,
			repair:       validServiceProject(),
			repairSet:    true,
			wantRepair:   1,
			wantProblem:  "surfaces must stay exactly as the previous revision (routes)",
			wantSurfaces: []string{"routes"},
		},
		{
			name:      "error - surfaces added to a surfaceless previous refuse before repair spend",
			revised:   validServiceProject(),
			repair:    validServiceProject(),
			repairSet: true,
			setup: func(store *fakeStore) {
				previous := installedServiceProject(2)
				previous.Surfaces = nil
				store.projects["forum"] = previous
			},
			wantErr:    true,
			wantErrIs:  modgen.ErrReviseSurfacesChanged,
			wantRepair: 0,
		},
		{
			name:    "success - reordered surfaces install the previous list exactly",
			revised: reordered,
			setup: func(store *fakeStore) {
				previous := installedServiceProject(2)
				previous.Surfaces = []string{"routes", "migrations"}
				store.projects["forum"] = previous
			},
			wantRepair:   0,
			wantSurfaces: []string{"routes", "migrations"},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			if tt.setup != nil {
				tt.setup(store)
			} else {
				store.projects["forum"] = installedServiceProject(2)
			}
			gen := &fakeGeneration{revised: tt.revised, repair: tt.repair, repairSet: tt.repairSet}
			svc := modgen.NewService(gen, modgen.NewValidator(), store, nil)
			project, _, revision, err := svc.Revise(context.Background(), "forum", []string{"add a health route"})
			if tt.wantErr {
				require.ErrorIs(t, err, tt.wantErrIs)
				assert.Equal(t, tt.wantRepair, gen.calls)
				assert.Equal(t, tt.wantSurfaces, store.projects["forum"].Surfaces)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, 3, revision.Number)
			assert.Equal(t, tt.wantRepair, gen.calls)
			assert.Equal(t, tt.wantSurfaces, project.Surfaces)
			assert.Equal(t, tt.wantSurfaces, store.projects["forum"].Surfaces)
			if tt.wantProblem != "" {
				assert.Contains(t, strings.Join(gen.problems, "\n"), tt.wantProblem)
			}
		})
	}
}

func TestServiceReviseRestore(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, svc *modgen.Service)
	}{
		{
			name: "success - restore returns the previous revision",
			run: func(t *testing.T, svc *modgen.Service) {
				revisions, err := svc.Revisions(context.Background(), "forum")
				require.NoError(t, err)
				assert.Len(t, revisions, 1)
				revision, err := svc.RestoreRevision(context.Background(), "forum", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, revision.Number)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			store.projects["forum"] = installedServiceProject(1)
			_, err := store.Revise(context.Background(), validServiceProject(), []string{"first"})
			require.NoError(t, err)
			svc := modgen.NewService(&fakeGeneration{}, modgen.NewValidator(), store, nil)
			tt.run(t, svc)
		})
	}
}

func TestServiceReviseRestoreUnknown(t *testing.T) {
	tests := []struct {
		name    string
		setup   func() *modgen.Service
		run     func(t *testing.T, svc *modgen.Service)
		wantErr bool
	}{
		{
			name: "error - restore unknown revision",
			setup: func() *modgen.Service {
				store := newFakeStore()
				store.projects["forum"] = installedServiceProject(1)
				return modgen.NewService(&fakeGeneration{}, modgen.NewValidator(), store, nil)
			},
			run: func(t *testing.T, svc *modgen.Service) {
				_, err := svc.RestoreRevision(context.Background(), "forum", 9)
				require.ErrorIs(t, err, modgen.ErrRevisionNotFound)
			},
			wantErr: true,
		},
		{
			name: "error - revisions without a store",
			setup: func() *modgen.Service {
				return modgen.NewService(&fakeGeneration{}, modgen.NewValidator(), nil, nil)
			},
			run: func(t *testing.T, svc *modgen.Service) {
				_, err := svc.Revisions(context.Background(), "forum")
				require.ErrorIs(t, err, modgen.ErrProjectNotFound)
				_, err = svc.RestoreRevision(context.Background(), "forum", 1)
				require.ErrorIs(t, err, modgen.ErrProjectNotFound)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, tt.setup())
		})
	}
}

func TestProjectManifestEffectiveRevision(t *testing.T) {
	tests := []struct {
		name     string
		manifest modgen.ProjectManifest
		expected int
		wantErr  bool
	}{
		{
			name:     "success - stored revision",
			manifest: modgen.ProjectManifest{Revision: 7},
			expected: 7,
		},
		{
			name:     "success - older manifest reads as one",
			manifest: modgen.ProjectManifest{},
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.manifest.EffectiveRevision())
		})
	}
}

func TestServiceReviseOversizedFiles(t *testing.T) {
	oversized := installedServiceProject(2)
	oversized.Files = map[string]string{
		"module.go": strings.Repeat("x", 16001),
		"go.mod":    "module example.com/forum",
		"README.md": "forum",
	}
	tooMuchInTotal := installedServiceProject(2)
	tooMuchInTotal.Files = map[string]string{}
	for i := range 13 {
		tooMuchInTotal.Files["domain/file"+string(rune('a'+i))+".go"] = strings.Repeat("x", 16000)
	}
	atCap := installedServiceProject(2)
	atCap.Files = map[string]string{
		"module.go": strings.Repeat("x", 16000),
		"go.mod":    "module example.com/forum",
		"README.md": "forum",
	}
	// 192k of files fits the files-only budget, but the builder's
	// header plus a maximum feedback list pushes the prompt past it:
	// the guard must refuse before the model call, not omit files.
	blindWindow := installedServiceProject(2)
	blindWindow.Files = map[string]string{}
	for i := range 12 {
		blindWindow.Files["domain/file"+string(rune('a'+i))+".go"] = strings.Repeat("x", 16000)
	}
	maxFeedback := make([]string, 0, 20)
	for range 20 {
		maxFeedback = append(maxFeedback, strings.Repeat("y", 500))
	}

	tests := []struct {
		name       string
		previous   modgen.Project
		feedback   []string
		wantErr    bool
		wantErrIs  error
		wantRev    int
		wantRevise int
	}{
		{
			name:       "error - previous file over the prompt cap fails before the model call",
			previous:   oversized,
			wantErr:    true,
			wantErrIs:  modgen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "error - previous files over the prompt budget fail before the model call",
			previous:   tooMuchInTotal,
			wantErr:    true,
			wantErrIs:  modgen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "error - files under the budget plus feedback overhead fail before the model call",
			previous:   blindWindow,
			feedback:   maxFeedback,
			wantErr:    true,
			wantErrIs:  modgen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "success - previous file at the prompt cap revises whole",
			previous:   atCap,
			wantRev:    3,
			wantRevise: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			store.projects["forum"] = tt.previous
			gen := &fakeGeneration{revised: validServiceProject()}
			svc := modgen.NewService(gen, modgen.NewValidator(), store, nil)
			feedback := tt.feedback
			if len(feedback) == 0 {
				feedback = []string{"add a health route"}
			}
			_, _, revision, err := svc.Revise(context.Background(), "forum", feedback)
			if tt.wantErr {
				require.ErrorIs(t, err, tt.wantErrIs)
				assert.Equal(t, tt.wantRevise, gen.reviseCalls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantRev, revision.Number)
			assert.Equal(t, tt.wantRevise, gen.reviseCalls)
		})
	}
}
