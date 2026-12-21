package assistantwire

import (
	"errors"
	"fmt"
	"testing"

	assistantdomain "github.com/aristorinjuang/lesstruct/modules/assistant/domain"
	modgendomain "github.com/aristorinjuang/lesstruct/modules/modgen/domain"
	plugingendomain "github.com/aristorinjuang/lesstruct/modules/plugingen/domain"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	themegendomain "github.com/aristorinjuang/lesstruct/modules/themegen/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestReviseAdapterError(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name           string
		err            error
		unavailable    error
		tooLarge       error
		grantsChanged  error
		changedMessage string
		wantErrIs      error
		wantMessage    string
		wantSame       bool
	}{
		{
			name:        "success - theme generation unavailable maps to model unavailable",
			err:         themegendomain.ErrGenerationUnavailable,
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - plugin generation unavailable maps to model unavailable",
			err:         plugingendomain.ErrGenerationUnavailable,
			unavailable: plugingendomain.ErrGenerationUnavailable,
			tooLarge:    plugingendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - module generation unavailable maps to model unavailable",
			err:         modgendomain.ErrGenerationUnavailable,
			unavailable: modgendomain.ErrGenerationUnavailable,
			tooLarge:    modgendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrModelUnavailable,
		},
		{
			name:        "success - wrapped theme too-large maps to a validation error",
			err:         fmt.Errorf("%w: %w: previous files exceed the budget", themegendomain.ErrReviseTooLarge, themegendomain.ErrGenerationFailed),
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:        "success - plugin too-large maps to a validation error",
			err:         plugingendomain.ErrReviseTooLarge,
			unavailable: plugingendomain.ErrGenerationUnavailable,
			tooLarge:    plugingendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:        "success - module too-large maps to a validation error",
			err:         modgendomain.ErrReviseTooLarge,
			unavailable: modgendomain.ErrGenerationUnavailable,
			tooLarge:    modgendomain.ErrReviseTooLarge,
			wantErrIs:   assistantdomain.ErrInvalidRequest,
			wantMessage: "previous files are too large to revise",
		},
		{
			name:           "success - plugin grants changed maps to a validation error",
			err:            fmt.Errorf("%w: %w: a revision keeps its grants", plugingendomain.ErrReviseGrantsChanged, plugingendomain.ErrGenerationFailed),
			unavailable:    plugingendomain.ErrGenerationUnavailable,
			tooLarge:       plugingendomain.ErrReviseTooLarge,
			grantsChanged:  plugingendomain.ErrReviseGrantsChanged,
			changedMessage: "a revision keeps hooks and capabilities; generate a new plugin instead",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "a revision keeps hooks and capabilities; generate a new plugin instead",
		},
		{
			name:           "success - theme not generated maps to a validation error",
			err:            fmt.Errorf("%w: only generated themes can be revised", themegendomain.ErrThemeNotGenerated),
			unavailable:    themegendomain.ErrGenerationUnavailable,
			tooLarge:       themegendomain.ErrReviseTooLarge,
			grantsChanged:  themegendomain.ErrThemeNotGenerated,
			changedMessage: "only generated themes can be revised",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "only generated themes can be revised",
		},
		{
			name:           "success - module surfaces changed maps to a validation error",
			err:            fmt.Errorf("%w: %w: a revision keeps its declared surfaces", modgendomain.ErrReviseSurfacesChanged, modgendomain.ErrGenerationFailed),
			unavailable:    modgendomain.ErrGenerationUnavailable,
			tooLarge:       modgendomain.ErrReviseTooLarge,
			grantsChanged:  modgendomain.ErrReviseSurfacesChanged,
			changedMessage: "a revision keeps its declared surfaces; generate a new module instead",
			wantErrIs:      assistantdomain.ErrInvalidRequest,
			wantMessage:    "a revision keeps its declared surfaces; generate a new module instead",
		},
		{
			name:        "success - other errors pass through unchanged",
			err:         boom,
			unavailable: themegendomain.ErrGenerationUnavailable,
			tooLarge:    themegendomain.ErrReviseTooLarge,
			wantSame:    true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapped := reviseAdapterError(tt.err, tt.unavailable, tt.tooLarge, tt.grantsChanged, tt.changedMessage)
			if tt.wantSame {
				assert.Equal(t, tt.err, mapped)
				return
			}
			require.ErrorIs(t, mapped, tt.wantErrIs)
			if tt.wantMessage != "" {
				assert.Contains(t, mapped.Error(), tt.wantMessage)
			}
		})
	}
}

func TestRestoreAdapterError(t *testing.T) {
	boom := errors.New("boom")

	tests := []struct {
		name             string
		err              error
		notFound         error
		revisionNotFound error
		wantErrIs        error
		wantMessage      string
		wantSame         bool
	}{
		{
			name:             "success - theme not found maps to a validation error",
			err:              themegendomain.ErrThemeNotFound,
			notFound:         themegendomain.ErrThemeNotFound,
			revisionNotFound: themegendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - plugin revision not found maps to a validation error",
			err:              plugingendomain.ErrRevisionNotFound,
			notFound:         plugingendomain.ErrProjectNotFound,
			revisionNotFound: plugingendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - module project not found maps to a validation error",
			err:              modgendomain.ErrProjectNotFound,
			notFound:         modgendomain.ErrProjectNotFound,
			revisionNotFound: modgendomain.ErrRevisionNotFound,
			wantErrIs:        assistantdomain.ErrInvalidRequest,
			wantMessage:      "that revision is no longer kept",
		},
		{
			name:             "success - other errors pass through unchanged",
			err:              boom,
			notFound:         themegendomain.ErrThemeNotFound,
			revisionNotFound: themegendomain.ErrRevisionNotFound,
			wantSame:         true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			mapped := restoreAdapterError(tt.err, tt.notFound, tt.revisionNotFound)
			if tt.wantSame {
				assert.Equal(t, tt.err, mapped)
				return
			}
			require.ErrorIs(t, mapped, tt.wantErrIs)
			assert.Contains(t, mapped.Error(), tt.wantMessage)
		})
	}
}

func TestPostTypeAdapterErrorChangedAndCountUnavailable(t *testing.T) {
	tests := []struct {
		name    string
		err     error
		wantMsg string
	}{
		{
			name:    "error - changed since plan asks for a retry",
			err:     fmt.Errorf("post type %q: %w", "recipe", posttype.ErrPostTypeChanged),
			wantMsg: "changed since plan; try again",
		},
		{
			name:    "error - count failure is owner-safe",
			err:     fmt.Errorf("counting field values for post type %q: %w: %w", "recipe", posttype.ErrPostTypeCountUnavailable, errors.New("boom")),
			wantMsg: "could not count the posts for this post type; try again",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			err := postTypeAdapterError(tt.err, "recipe")

			require.Error(t, err)
			assert.Contains(t, err.Error(), tt.wantMsg)
			assert.ErrorIs(t, err, assistantdomain.ErrInvalidRequest)
		})
	}
}
