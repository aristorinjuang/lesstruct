package plugingen_test

import (
	"context"
	"strings"
	"testing"

	plugingen "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func installedProject(revision int) plugingen.Project {
	project := validProject()
	project.Revision = revision
	return project
}

func TestServiceRevise(t *testing.T) {
	broken := plugingen.NewProject("my-plugin", "go", []string{"before_save"}, []string{"log_info"}, map[string]string{
		"main.go": "package main\nfunc main( {",
		"go.mod":  "module example",
	}, "")
	granted := installedProject(2)
	granted.Capabilities = []string{"log_info", "http_get"}
	granted.HTTPPatterns = []string{"https://api.example.com/*"}
	granted.DBPermissions = []string{"read:content"}
	stripped := validProject()
	stripped.Capabilities = nil
	stripped.HTTPPatterns = nil
	stripped.DBPermissions = nil
	extraGranted := validProject()
	extraGranted.Capabilities = []string{"log_info", "http_get", "http_post"}
	extraGranted.HTTPPatterns = []string{"https://api.example.com/*", "https://other.example.com/*"}
	extraGranted.DBPermissions = []string{"read:content", "write:content"}
	strippedBroken := plugingen.NewProject("my-plugin", "go", []string{"before_save"}, nil, map[string]string{
		"main.go": "package main\nfunc main( {",
		"go.mod":  "module example",
	}, "")

	tests := []struct {
		name              string
		feedback          []string
		gen               *fakeGeneration
		generation        plugingen.PluginGenerationService
		setup             func(store *fakeStore)
		reviseName        string
		wantErr           bool
		wantErrIs         error
		wantRev           int
		wantRepair        int
		wantProblem       string
		wantCapabilities  []string
		wantHTTPPatterns  []string
		wantDBPermissions []string
	}{
		{
			name:       "success - installs revision+1 and returns report",
			feedback:   []string{"log a shorter message"},
			gen:        &fakeGeneration{revised: validProject()},
			wantRev:    3,
			wantRepair: 0,
		},
		{
			name:       "success - invalid result repaired with feedback as problems",
			feedback:   []string{"log a shorter message"},
			gen:        &fakeGeneration{revised: broken, repair: validProject()},
			wantRev:    3,
			wantRepair: 1,
		},
		{
			name:     "success - grants changed alongside broken code are repaired to the previous grants",
			feedback: []string{"log a shorter message"},
			gen:      &fakeGeneration{revised: strippedBroken, repair: granted},
			setup: func(store *fakeStore) {
				store.projects["my-plugin"] = granted
			},
			wantRev:           3,
			wantRepair:        1,
			wantProblem:       "project-capabilities: capabilities must stay exactly as the previous revision (log_info, http_get)",
			wantCapabilities:  []string{"log_info", "http_get"},
			wantHTTPPatterns:  []string{"https://api.example.com/*"},
			wantDBPermissions: []string{"read:content"},
		},
		{
			name:     "error - emptied grants refuse before repair spend and keep the previous revision",
			feedback: []string{"log a shorter message"},
			gen:      &fakeGeneration{revised: stripped, repair: granted},
			setup: func(store *fakeStore) {
				store.projects["my-plugin"] = granted
			},
			wantErr:           true,
			wantErrIs:         plugingen.ErrReviseGrantsChanged,
			wantRepair:        0,
			wantCapabilities:  []string{"log_info", "http_get"},
			wantHTTPPatterns:  []string{"https://api.example.com/*"},
			wantDBPermissions: []string{"read:content"},
		},
		{
			name:     "error - added grants refuse before repair spend and keep the previous revision",
			feedback: []string{"log a shorter message"},
			gen:      &fakeGeneration{revised: extraGranted, repair: granted},
			setup: func(store *fakeStore) {
				store.projects["my-plugin"] = granted
			},
			wantErr:           true,
			wantErrIs:         plugingen.ErrReviseGrantsChanged,
			wantRepair:        0,
			wantCapabilities:  []string{"log_info", "http_get"},
			wantHTTPPatterns:  []string{"https://api.example.com/*"},
			wantDBPermissions: []string{"read:content"},
		},
		{
			name:     "error - a repair that fixes the code but not the grants refuses without another repair",
			feedback: []string{"log a shorter message"},
			gen:      &fakeGeneration{revised: strippedBroken, repair: stripped},
			setup: func(store *fakeStore) {
				store.projects["my-plugin"] = granted
			},
			wantErr:           true,
			wantErrIs:         plugingen.ErrReviseGrantsChanged,
			wantRepair:        1,
			wantCapabilities:  []string{"log_info", "http_get"},
			wantHTTPPatterns:  []string{"https://api.example.com/*"},
			wantDBPermissions: []string{"read:content"},
		},
		{
			name:      "error - empty feedback",
			feedback:  nil,
			gen:       &fakeGeneration{revised: validProject()},
			wantErr:   true,
			wantErrIs: plugingen.ErrInvalidFeedback,
		},
		{
			name:      "error - too many feedback items",
			feedback:  feedbackItems(21),
			gen:       &fakeGeneration{revised: validProject()},
			wantErr:   true,
			wantErrIs: plugingen.ErrInvalidFeedback,
		},
		{
			name:      "error - feedback item too long",
			feedback:  []string{strings.Repeat("x", 501)},
			gen:       &fakeGeneration{revised: validProject()},
			wantErr:   true,
			wantErrIs: plugingen.ErrInvalidFeedback,
		},
		{
			name:      "error - no model configured",
			feedback:  []string{"shorter log"},
			wantErr:   true,
			wantErrIs: plugingen.ErrGenerationUnavailable,
		},
		{
			name:      "error - model fails",
			feedback:  []string{"shorter log"},
			gen:       &fakeGeneration{reviseErr: assert.AnError},
			wantErr:   true,
			wantErrIs: assert.AnError,
		},
		{
			name:       "error - unknown name",
			feedback:   []string{"shorter log"},
			gen:        &fakeGeneration{revised: validProject()},
			setup:      func(store *fakeStore) {},
			reviseName: "missing-plugin",
			wantErr:    true,
			wantErrIs:  plugingen.ErrProjectNotFound,
		},
		{
			name:     "error - manifest-less project refuses before the model call",
			feedback: []string{"shorter log"},
			gen:      &fakeGeneration{revised: validProject()},
			setup: func(store *fakeStore) {
				previous := installedProject(2)
				previous.ManifestMissing = true
				store.projects["my-plugin"] = previous
			},
			wantErr:   true,
			wantErrIs: plugingen.ErrProjectNotGenerated,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			if tt.setup != nil {
				tt.setup(store)
			} else {
				store.projects["my-plugin"] = installedProject(2)
			}
			name := tt.reviseName
			if name == "" {
				name = "my-plugin"
			}
			generation := tt.generation
			if generation == nil && tt.gen != nil {
				generation = &genAdapter{inner: tt.gen}
			}
			svc := plugingen.NewService(generation, nil, store, nil)
			project, report, revision, err := svc.Revise(context.Background(), name, tt.feedback)
			if tt.wantErr {
				require.ErrorIs(t, err, tt.wantErrIs)
				if tt.gen != nil {
					assert.Equal(t, tt.wantRepair, tt.gen.calls)
				}
				if tt.wantCapabilities != nil {
					assert.Equal(t, tt.wantCapabilities, store.projects[name].Capabilities)
					assert.Equal(t, tt.wantHTTPPatterns, store.projects[name].HTTPPatterns)
					assert.Equal(t, tt.wantDBPermissions, store.projects[name].DBPermissions)
				}
				return
			}
			require.NoError(t, err)
			assert.True(t, report.Valid)
			assert.Equal(t, tt.wantRev, revision.Number)
			assert.Equal(t, tt.wantRev, project.Revision)
			assert.Equal(t, tt.wantRepair, tt.gen.calls)
			if tt.gen.calls > 0 {
				assert.Contains(t, tt.gen.problems, "log a shorter message")
			}
			if tt.wantProblem != "" {
				assert.Contains(t, strings.Join(tt.gen.problems, "\n"), tt.wantProblem)
			}
			if tt.wantCapabilities != nil {
				assert.Equal(t, tt.wantCapabilities, project.Capabilities)
				assert.Equal(t, tt.wantHTTPPatterns, project.HTTPPatterns)
				assert.Equal(t, tt.wantDBPermissions, project.DBPermissions)
				assert.Equal(t, tt.wantCapabilities, store.projects[name].Capabilities)
				assert.Equal(t, tt.wantHTTPPatterns, store.projects[name].HTTPPatterns)
				assert.Equal(t, tt.wantDBPermissions, store.projects[name].DBPermissions)
			}
		})
	}
}

func feedbackItems(count int) []string {
	items := make([]string, count)
	for i := range items {
		items[i] = "change"
	}
	return items
}

func TestServiceReviseRestore(t *testing.T) {
	tests := []struct {
		name    string
		setup   func(t *testing.T, store *fakeStore)
		run     func(t *testing.T, svc *plugingen.Service, store *fakeStore)
		wantErr bool
	}{
		{
			name: "success - restore returns the previous revision",
			setup: func(t *testing.T, store *fakeStore) {
				store.projects["my-plugin"] = installedProject(1)
				_, err := store.Revise(context.Background(), validProject(), []string{"first"})
				require.NoError(t, err)
			},
			run: func(t *testing.T, svc *plugingen.Service, store *fakeStore) {
				revisions, err := svc.Revisions(context.Background(), "my-plugin")
				require.NoError(t, err)
				assert.Len(t, revisions, 1)
				revision, err := svc.RestoreRevision(context.Background(), "my-plugin", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, revision.Number)
			},
		},
		{
			name:  "error - restore unknown revision",
			setup: func(t *testing.T, store *fakeStore) { store.projects["my-plugin"] = installedProject(1) },
			run: func(t *testing.T, svc *plugingen.Service, _ *fakeStore) {
				_, err := svc.RestoreRevision(context.Background(), "my-plugin", 9)
				require.ErrorIs(t, err, plugingen.ErrRevisionNotFound)
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newFakeStore()
			tt.setup(t, store)
			svc := plugingen.NewService(&genAdapter{inner: &fakeGeneration{}}, nil, store, nil)
			tt.run(t, svc, store)
		})
	}
}

func TestProjectManifestEffectiveRevision(t *testing.T) {
	tests := []struct {
		name     string
		manifest plugingen.ProjectManifest
		expected int
		wantErr  bool
	}{
		{
			name:     "success - stored revision",
			manifest: plugingen.ProjectManifest{Revision: 5},
			expected: 5,
		},
		{
			name:     "success - older manifest reads as one",
			manifest: plugingen.ProjectManifest{},
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.manifest.EffectiveRevision())
		})
	}
}

func TestServiceReviseOversizedFile(t *testing.T) {
	oversized := installedProject(2)
	oversized.Files = map[string]string{
		"main.go": strings.Repeat("x", 16001),
		"go.mod":  "module example",
	}
	tooMuchInTotal := installedProject(2)
	tooMuchInTotal.Files = map[string]string{}
	for i := range 13 {
		tooMuchInTotal.Files["file"+string(rune('a'+i))+".go"] = strings.Repeat("x", 16000)
	}
	// 192k of files fits the files-only budget, but the builder's
	// header plus a maximum feedback list pushes the prompt past it:
	// the guard must refuse before the model call.
	blindWindow := installedProject(2)
	blindWindow.Files = map[string]string{}
	for i := range 12 {
		blindWindow.Files["file"+string(rune('a'+i))+".go"] = strings.Repeat("x", 16000)
	}
	// The same 192k of files fits with short feedback, but the
	// free-form HTTP patterns the builder restates as previous
	// declarations push the prompt past the budget: the guard counts
	// the declarations block at its actual length.
	declarationsBlind := installedProject(2)
	declarationsBlind.Files = map[string]string{}
	for i := range 12 {
		declarationsBlind.Files["file"+string(rune('a'+i))+".go"] = strings.Repeat("x", 16000)
	}
	declarationsBlind.HTTPPatterns = []string{strings.Repeat("x", 10000)}
	maxFeedback := make([]string, 0, 20)
	for range 20 {
		maxFeedback = append(maxFeedback, strings.Repeat("y", 500))
	}
	atCap := installedProject(2)
	atCap.Files = map[string]string{
		"main.go": strings.Repeat("x", 16000),
		"go.mod":  "module example",
	}

	tests := []struct {
		name       string
		previous   plugingen.Project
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
			wantErrIs:  plugingen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "error - previous files over the prompt budget fail before the model call",
			previous:   tooMuchInTotal,
			wantErr:    true,
			wantErrIs:  plugingen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "error - files under the budget plus feedback overhead fail before the model call",
			previous:   blindWindow,
			feedback:   maxFeedback,
			wantErr:    true,
			wantErrIs:  plugingen.ErrReviseTooLarge,
			wantRevise: 0,
		},
		{
			name:       "error - files under the budget plus a large declarations block fail before the model call",
			previous:   declarationsBlind,
			wantErr:    true,
			wantErrIs:  plugingen.ErrReviseTooLarge,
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
			store.projects["my-plugin"] = tt.previous
			gen := &fakeGeneration{revised: validProject()}
			svc := plugingen.NewService(&genAdapter{inner: gen}, nil, store, nil)
			feedback := tt.feedback
			if len(feedback) == 0 {
				feedback = []string{"shorter log"}
			}
			_, _, revision, err := svc.Revise(context.Background(), "my-plugin", feedback)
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
