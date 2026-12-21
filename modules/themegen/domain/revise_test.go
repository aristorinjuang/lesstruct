package themegen_test

import (
	"context"
	"strings"
	"testing"

	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func installedTheme(revision int, files map[string]string) themegendomain.Theme {
	theme := themegendomain.NewTheme("candle-shop", themegendomain.EditionBlog, files, "")
	theme.Revision = revision
	return theme
}

func TestServiceRevise(t *testing.T) {
	previous := installedTheme(2, map[string]string{"static/base.css": ":root{}"})
	revised := installedTheme(0, map[string]string{"static/base.css": ":root{--color-accent:red}"})
	broken := installedTheme(0, map[string]string{"static/base.css": ":root{"})

	tests := []struct {
		name       string
		feedback   []string
		scripted   *scriptedGeneration
		generation themegendomain.ThemeGenerationService
		wantErr    error
		wantRev    int
		wantRepair int
		storeTheme bool
	}{
		{
			name:       "success - installs revision+1 and returns report",
			feedback:   []string{"make the header smaller"},
			scripted:   &scriptedGeneration{revised: revised},
			wantRev:    3,
			storeTheme: true,
		},
		{
			name:       "success - invalid result repaired with feedback as problems",
			feedback:   []string{"make the header smaller"},
			scripted:   &scriptedGeneration{revised: broken, repairs: []themegendomain.Theme{revised}},
			wantRev:    3,
			wantRepair: 1,
			storeTheme: true,
		},
		{
			name:     "error - empty feedback",
			feedback: nil,
			scripted: &scriptedGeneration{revised: revised},
			wantErr:  themegendomain.ErrInvalidFeedback,
		},
		{
			name:     "error - whitespace feedback",
			feedback: []string{"   "},
			scripted: &scriptedGeneration{revised: revised},
			wantErr:  themegendomain.ErrInvalidFeedback,
		},
		{
			name:     "error - too many feedback items",
			feedback: feedbackOf(21),
			scripted: &scriptedGeneration{revised: revised},
			wantErr:  themegendomain.ErrInvalidFeedback,
		},
		{
			name:     "error - feedback item too long",
			feedback: []string{strings.Repeat("x", 501)},
			scripted: &scriptedGeneration{revised: revised},
			wantErr:  themegendomain.ErrInvalidFeedback,
		},
		{
			name:       "error - no model configured",
			feedback:   []string{"smaller header"},
			generation: nil,
			wantErr:    themegendomain.ErrGenerationUnavailable,
		},
		{
			name:     "error - model fails",
			feedback: []string{"smaller header"},
			scripted: &scriptedGeneration{reviseErr: assert.AnError},
			wantErr:  assert.AnError,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStubStore()
			store.themes["candle-shop"] = previous
			generation := tt.generation
			if generation == nil && tt.scripted != nil {
				generation = tt.scripted
			}
			svc := themegendomain.NewService(generation, nil, store, nil, themegendomain.EditionBlog)
			theme, report, revision, err := svc.Revise(context.Background(), "candle-shop", tt.feedback, themegendomain.EditionBlog)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, previous, store.themes["candle-shop"])
				return
			}
			require.NoError(t, err)
			assert.True(t, report.Valid)
			assert.Equal(t, tt.wantRev, revision.Number)
			assert.Equal(t, tt.wantRev, theme.Revision)
			assert.Equal(t, "candle-shop", theme.Name)
			assert.Equal(t, tt.wantRepair, tt.scripted.repairCalls)
			if tt.scripted.repairCalls > 0 {
				assert.Contains(t, tt.scripted.problems[0], "make the header smaller")
			}
			if tt.storeTheme {
				assert.Equal(t, ":root{--color-accent:red}", store.themes["candle-shop"].Files["static/base.css"])
			}
		})
	}
}

func TestServiceReviseBranches(t *testing.T) {
	tests := []struct {
		name      string
		setup     func(t *testing.T) *themegendomain.Service
		run       func(t *testing.T, svc *themegendomain.Service)
		wantErr   error
		wantErrId string
	}{
		{
			name: "error - revise without a store",
			setup: func(t *testing.T) *themegendomain.Service {
				return themegendomain.NewService(&scriptedGeneration{}, nil, nil, nil, themegendomain.EditionBlog)
			},
			run: func(t *testing.T, svc *themegendomain.Service) {
				_, _, _, err := svc.Revise(context.Background(), "candle-shop", []string{"x"}, themegendomain.EditionBlog)
				require.ErrorIs(t, err, themegendomain.ErrThemeNotFound)
			},
		},
		{
			name: "error - unrepairable revision fails validation",
			setup: func(t *testing.T) *themegendomain.Service {
				store := newStubStore()
				store.themes["candle-shop"] = installedTheme(1, map[string]string{"static/base.css": ":root{}"})
				broken := installedTheme(0, map[string]string{"static/base.css": ":root{"})
				return themegendomain.NewService(&scriptedGeneration{revised: broken}, nil, store, nil, themegendomain.EditionBlog)
			},
			run: func(t *testing.T, svc *themegendomain.Service) {
				_, report, _, err := svc.Revise(context.Background(), "candle-shop", []string{"x"}, themegendomain.EditionBlog)
				require.ErrorIs(t, err, themegendomain.ErrGenerationFailed)
				assert.False(t, report.Valid)
			},
		},
		{
			name: "success - revisions and restore delegate",
			setup: func(t *testing.T) *themegendomain.Service {
				store := newStubStore()
				store.themes["candle-shop"] = installedTheme(1, map[string]string{"static/base.css": ":root{}"})
				_, err := store.Revise(context.Background(), installedTheme(0, map[string]string{"static/base.css": ":root{--x:1}"}), []string{"first"})
				require.NoError(t, err)
				return themegendomain.NewService(&scriptedGeneration{}, nil, store, nil, themegendomain.EditionBlog)
			},
			run: func(t *testing.T, svc *themegendomain.Service) {
				revisions, err := svc.Revisions(context.Background(), "candle-shop")
				require.NoError(t, err)
				assert.Len(t, revisions, 1)
				revision, err := svc.RestoreRevision(context.Background(), "candle-shop", 1)
				require.NoError(t, err)
				assert.Equal(t, 3, revision.Number)
			},
		},
		{
			name: "error - revisions and restore without a store",
			setup: func(t *testing.T) *themegendomain.Service {
				return themegendomain.NewService(&scriptedGeneration{}, nil, nil, nil, themegendomain.EditionBlog)
			},
			run: func(t *testing.T, svc *themegendomain.Service) {
				_, err := svc.Revisions(context.Background(), "candle-shop")
				require.ErrorIs(t, err, themegendomain.ErrThemeNotFound)
				_, err = svc.RestoreRevision(context.Background(), "candle-shop", 1)
				require.ErrorIs(t, err, themegendomain.ErrThemeNotFound)
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tt.run(t, tt.setup(t))
		})
	}
}

func TestThemeManifestEffectiveRevision(t *testing.T) {
	tests := []struct {
		name     string
		manifest themegendomain.ThemeManifest
		expected int
		wantErr  bool
	}{
		{
			name:     "success - stored revision",
			manifest: themegendomain.ThemeManifest{Revision: 4},
			expected: 4,
		},
		{
			name:     "success - older manifest reads as one",
			manifest: themegendomain.ThemeManifest{},
			expected: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, tt.manifest.EffectiveRevision())
		})
	}
}

func feedbackOf(count int) []string {
	items := make([]string, count)
	for i := range items {
		items[i] = "change"
	}
	return items
}

func TestServiceReviseUnknownName(t *testing.T) {
	tests := []struct {
		name     string
		setup    func(store *stubStore)
		wantErr  error
		wantErrB bool
		restore  int
	}{
		{
			name:    "error - unknown name",
			setup:   func(store *stubStore) {},
			wantErr: themegendomain.ErrThemeNotFound,
		},
		{
			name: "success - restore returns the previous revision",
			setup: func(store *stubStore) {
				store.themes["candle-shop"] = installedTheme(1, map[string]string{"static/base.css": ":root{}"})
				_, err := store.Revise(context.Background(), installedTheme(0, map[string]string{"static/base.css": ":root{--x:1}"}), []string{"first"})
				require.NoError(t, err)
			},
			wantErrB: false,
			restore:  1,
		},
		{
			name: "error - restore unknown revision",
			setup: func(store *stubStore) {
				store.themes["candle-shop"] = installedTheme(1, map[string]string{"static/base.css": ":root{}"})
			},
			wantErr:  themegendomain.ErrRevisionNotFound,
			wantErrB: true,
			restore:  9,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStubStore()
			tt.setup(store)
			svc := themegendomain.NewService(&scriptedGeneration{}, nil, store, nil, themegendomain.EditionBlog)
			if tt.restore > 0 {
				revision, err := svc.RestoreRevision(context.Background(), "candle-shop", tt.restore)
				if tt.wantErr != nil {
					require.ErrorIs(t, err, tt.wantErr)
					return
				}
				require.NoError(t, err)
				assert.Equal(t, 3, revision.Number)
				assert.Equal(t, ":root{}", store.themes["candle-shop"].Files["static/base.css"])
				return
			}
			_, _, _, err := svc.Revise(context.Background(), "candle-shop", []string{"x"}, themegendomain.EditionBlog)
			require.ErrorIs(t, err, tt.wantErr)
		})
	}
}

func TestServiceReviseActiveTheme(t *testing.T) {
	revised := installedTheme(0, map[string]string{"static/base.css": ":root{--color-accent:red}"})

	tests := []struct {
		name           string
		active         bool
		wantErr        error
		wantReviseCall int
	}{
		{
			name:           "error - active theme refused before the model call",
			active:         true,
			wantErr:        themegendomain.ErrThemeActive,
			wantReviseCall: 0,
		},
		{
			name:           "success - inactive theme revises",
			active:         false,
			wantReviseCall: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStubStore()
			store.themes["candle-shop"] = installedTheme(2, map[string]string{"static/base.css": ":root{}"})
			if tt.active {
				store.active = "candle-shop"
			}
			generation := &scriptedGeneration{revised: revised}
			svc := themegendomain.NewService(generation, nil, store, nil, themegendomain.EditionBlog)
			_, _, _, err := svc.Revise(context.Background(), "candle-shop", []string{"smaller header"}, themegendomain.EditionBlog)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantReviseCall, generation.reviseCalls)
		})
	}
}

func TestServiceReviseNotGenerated(t *testing.T) {
	revised := installedTheme(0, map[string]string{"static/base.css": ":root{--color-accent:red}"})

	tests := []struct {
		name           string
		source         string
		wantErr        error
		wantReviseCall int
	}{
		{
			name:           "error - manual theme refused before the model call",
			source:         "manual",
			wantErr:        themegendomain.ErrThemeNotGenerated,
			wantReviseCall: 0,
		},
		{
			name:           "error - uploaded theme refused before the model call",
			source:         "upload",
			wantErr:        themegendomain.ErrThemeNotGenerated,
			wantReviseCall: 0,
		},
		{
			name:           "success - generated theme revises",
			source:         "generated",
			wantReviseCall: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStubStore()
			store.sources = map[string]string{"candle-shop": tt.source}
			store.themes["candle-shop"] = installedTheme(2, map[string]string{"static/base.css": ":root{}"})
			generation := &scriptedGeneration{revised: revised}
			svc := themegendomain.NewService(generation, nil, store, nil, themegendomain.EditionBlog)
			_, _, _, err := svc.Revise(context.Background(), "candle-shop", []string{"smaller header"}, themegendomain.EditionBlog)
			if tt.wantErr != nil {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, ":root{}", store.themes["candle-shop"].Files["static/base.css"])
			} else {
				require.NoError(t, err)
			}
			assert.Equal(t, tt.wantReviseCall, generation.reviseCalls)
		})
	}
}

func TestServiceReviseOversizedFile(t *testing.T) {
	revised := installedTheme(0, map[string]string{"static/base.css": ":root{--color-accent:red}"})
	tooMuchInTotal := map[string]string{}
	for i := range 13 {
		tooMuchInTotal["static/file"+string(rune('a'+i))+".css"] = strings.Repeat("x", 16000)
	}
	// 192k of files fits the files-only budget, but the prompt header
	// plus a maximum feedback list pushes the prompt past it: the
	// guard must refuse before the model call.
	blindWindow := map[string]string{}
	for i := range 12 {
		blindWindow["static/file"+string(rune('a'+i))+".css"] = strings.Repeat("x", 16000)
	}
	maxFeedback := make([]string, 0, 20)
	for range 20 {
		maxFeedback = append(maxFeedback, strings.Repeat("y", 500))
	}

	tests := []struct {
		name        string
		files       map[string]string
		feedback    []string
		wantErr     error
		wantRev     int
		wantRevise  int
		wantErrBool bool
	}{
		{
			name:        "error - previous file over the prompt cap fails before the model call",
			files:       map[string]string{"static/base.css": strings.Repeat("x", 16001)},
			wantErr:     themegendomain.ErrReviseTooLarge,
			wantErrBool: true,
		},
		{
			name:        "error - previous files over the prompt budget fail before the model call",
			files:       tooMuchInTotal,
			wantErr:     themegendomain.ErrReviseTooLarge,
			wantErrBool: true,
		},
		{
			name:        "error - files under the budget plus feedback overhead fail before the model call",
			files:       blindWindow,
			feedback:    maxFeedback,
			wantErr:     themegendomain.ErrReviseTooLarge,
			wantErrBool: true,
		},
		{
			name:       "success - previous file at the prompt cap revises whole",
			files:      map[string]string{"static/base.css": strings.Repeat("x", 16000)},
			wantRev:    3,
			wantRevise: 1,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			store := newStubStore()
			store.themes["candle-shop"] = installedTheme(2, tt.files)
			generation := &scriptedGeneration{revised: revised}
			svc := themegendomain.NewService(generation, nil, store, nil, themegendomain.EditionBlog)
			feedback := tt.feedback
			if len(feedback) == 0 {
				feedback = []string{"smaller header"}
			}
			_, _, revision, err := svc.Revise(context.Background(), "candle-shop", feedback, themegendomain.EditionBlog)
			if tt.wantErrBool {
				require.ErrorIs(t, err, tt.wantErr)
				assert.Equal(t, tt.wantRevise, generation.reviseCalls)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantRev, revision.Number)
			assert.Equal(t, tt.wantRevise, generation.reviseCalls)
		})
	}
}
