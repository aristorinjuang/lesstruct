package blog

import (
	"context"
	"errors"
	"testing"

	"github.com/aristorinjuang/lesstruct/internal/config"
	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	contentmocks "github.com/aristorinjuang/lesstruct/internal/domain/content/mocks"
	"github.com/aristorinjuang/lesstruct/kernel"
	contentdomain "github.com/aristorinjuang/lesstruct/kernel/content"
	"github.com/aristorinjuang/lesstruct/modules/reactions"
	reactionapi "github.com/aristorinjuang/lesstruct/modules/reactions/api"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/mock"
	"github.com/stretchr/testify/require"
)

func TestNewReactionsContentLookup(t *testing.T) {
	tests := []struct {
		name         string
		id           int
		setupRepo    func(*contentmocks.MockRepository)
		want         reactiondomain.ContentInfo
		wantErr      error
		wantContains string
	}{
		{
			name: "success - projects author and post type",
			id:   5,
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetByID", mock.Anything, 5).Return(&contentdomain.Content{
					ID:       5,
					UserID:   7,
					PostType: "post",
				}, nil)
			},
			want: reactiondomain.ContentInfo{AuthorID: 7, PostType: "post"},
		},
		{
			name: "error - missing content translates to sentinel",
			id:   9,
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetByID", mock.Anything, 9).Return(nil, contentdomain.ErrContentNotFound)
			},
			wantErr: reactiondomain.ErrContentNotFound,
		},
		{
			name: "error - lookup failure propagates",
			id:   9,
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetByID", mock.Anything, 9).Return(nil, errors.New("database error"))
			},
			wantContains: "database error",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			tt.setupRepo(repo)
			content := contentservice.NewService(repo, nil, nil)

			info, err := NewReactionsContentLookup(content)(context.Background(), tt.id)

			if tt.wantContains != "" {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantContains)
				return
			}
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.want, info)
		})
	}
}

func TestNewReactionsContentResolver(t *testing.T) {
	tests := []struct {
		name      string
		slug      string
		setupRepo func(*contentmocks.MockRepository)
		wantID    int
		wantErr   error
	}{
		{
			name: "success - resolves published id",
			slug: "hello",
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetPublishedBySlugAny", mock.Anything, "hello").Return(&contentdomain.Content{
					ID: 5,
				}, nil)
			},
			wantID: 5,
		},
		{
			name: "error - missing translates to sentinel",
			slug: "gone",
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetPublishedBySlugAny", mock.Anything, "gone").Return(nil, contentdomain.ErrContentNotFound)
			},
			wantErr: reactionapi.ErrContentNotFound,
		},
		{
			name:      "error - invalid slug translates to not found",
			slug:      "Invalid_Slug",
			setupRepo: func(m *contentmocks.MockRepository) {},
			wantErr:   reactionapi.ErrContentNotFound,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			tt.setupRepo(repo)
			content := contentservice.NewService(repo, nil, nil)

			ref, err := NewReactionsContentResolver(content)(context.Background(), tt.slug)

			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorIs(t, err, tt.wantErr)
				return
			}

			require.NoError(t, err)
			assert.Equal(t, tt.wantID, ref.ID)
		})
	}
}

func TestNewReactionsContentProjector(t *testing.T) {
	tests := []struct {
		name      string
		setupRepo func(*contentmocks.MockRepository)
		wantLen   int
		wantErr   bool
	}{
		{
			name: "success - projects published and drops drafts",
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetByID", mock.Anything, 1).Return(&contentdomain.Content{
					Status: contentdomain.StatusPublished,
					ID:     1, Slug: "a", Title: "A", PostType: "post",
				}, nil)
				m.On("GetByID", mock.Anything, 2).Return(nil, contentdomain.ErrContentNotFound)
			},
			wantLen: 1,
			wantErr: false,
		},
		{
			name: "error - non-not-found propagates",
			setupRepo: func(m *contentmocks.MockRepository) {
				m.On("GetByID", mock.Anything, 1).Return(nil, errors.New("database error"))
			},
			wantLen: 0,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := contentmocks.NewMockRepository(t)
			tt.setupRepo(repo)
			content := contentservice.NewService(repo, nil, nil)

			cards, err := NewReactionsContentProjector(content)(context.Background(), []int{1, 2})
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Len(t, cards, tt.wantLen)
		})
	}
}

func TestReactionsConfigBlocks_RegistryGate(t *testing.T) {
	tests := []struct {
		name         string
		registered   bool
		wantEnabled  bool
		wantClap     bool
		wantReadLate bool
	}{
		{
			name:         "success - registered reports enabled",
			registered:   true,
			wantEnabled:  true,
			wantClap:     true,
			wantReadLate: true,
		},
		{
			name:         "success - unregistered reports disabled",
			registered:   false,
			wantEnabled:  false,
			wantClap:     false,
			wantReadLate: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			registry := kernel.NewRegistry()
			if tt.registered {
				require.NoError(t, registry.Register(reactions.New()))
			}
			blocks := reactionsConfigBlocks(registry, config.ReactionsConfig{})
			got := blocks()
			block, ok := got["reactions"].(map[string]any)
			require.True(t, ok)
			assert.Equal(t, tt.wantEnabled, block["enabled"])
			assert.Equal(t, tt.wantClap, block["clap"])
			assert.Equal(t, tt.wantReadLate, block["readLater"])
		})
	}
}
