package reactions_test

import (
	"context"
	"errors"
	"testing"
	"time"

	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubRepo struct {
	addClapsFunc      func(ctx context.Context, contentID int, userID int, count int, maxClaps int) (*reactiondomain.Reaction, error)
	setReadLaterFunc  func(ctx context.Context, contentID int, userID int, marked bool, nowUnix int64) (*reactiondomain.Reaction, error)
	getFunc           func(ctx context.Context, contentID int, userID int) (*reactiondomain.Reaction, error)
	totalsFunc        func(ctx context.Context, contentID int) (reactiondomain.Counts, error)
	totalsManyFunc    func(ctx context.Context, ids []int) (map[int]reactiondomain.Counts, error)
	listReadLaterFunc func(ctx context.Context, userID int, afterTime int64, afterID int, limit int) ([]*reactiondomain.Reaction, error)
	deleteFunc        func(ctx context.Context, userID int) error
}

func (s *stubRepo) AddClaps(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
	maxClaps int,
) (*reactiondomain.Reaction, error) {
	return s.addClapsFunc(ctx, contentID, userID, count, maxClaps)
}

func (s *stubRepo) SetReadLater(
	ctx context.Context,
	contentID int,
	userID int,
	marked bool,
	nowUnix int64,
) (*reactiondomain.Reaction, error) {
	return s.setReadLaterFunc(ctx, contentID, userID, marked, nowUnix)
}

func (s *stubRepo) Get(
	ctx context.Context,
	contentID int,
	userID int,
) (*reactiondomain.Reaction, error) {
	return s.getFunc(ctx, contentID, userID)
}

func (s *stubRepo) Totals(
	ctx context.Context,
	contentID int,
) (reactiondomain.Counts, error) {
	return s.totalsFunc(ctx, contentID)
}

func (s *stubRepo) TotalsMany(
	ctx context.Context,
	ids []int,
) (map[int]reactiondomain.Counts, error) {
	return s.totalsManyFunc(ctx, ids)
}

func (s *stubRepo) ListReadLater(
	ctx context.Context,
	userID int,
	afterTime int64,
	afterID int,
	limit int,
) ([]*reactiondomain.Reaction, error) {
	return s.listReadLaterFunc(ctx, userID, afterTime, afterID, limit)
}

func (s *stubRepo) DeleteByUserID(ctx context.Context, userID int) error {
	return s.deleteFunc(ctx, userID)
}

func allowContent(authorID int, postType string, err error) reactiondomain.ContentLookup {
	return func(context.Context, int) (reactiondomain.ContentInfo, error) {
		if err != nil {
			return reactiondomain.ContentInfo{}, err
		}
		return reactiondomain.ContentInfo{
			AuthorID: authorID,
			PostType: postType,
		}, nil
	}
}

func projectCards(
	cards map[int]reactiondomain.ContentCard,
	err error,
) reactiondomain.ContentProjector {
	return func(context.Context, []int) (map[int]reactiondomain.ContentCard, error) {
		return cards, err
	}
}

func enabledConfig() reactiondomain.Config {
	return reactiondomain.Config{
		Enabled:          true,
		ClapEnabled:      true,
		ReadLaterEnabled: true,
		MaxClaps:         reactiondomain.DefaultMaxClaps,
		ShowCounts:       true,
	}
}

func baseStub() *stubRepo {
	return &stubRepo{
		addClapsFunc: func(context.Context, int, int, int, int) (*reactiondomain.Reaction, error) {
			return &reactiondomain.Reaction{ContentID: 1, UserID: 2, Claps: 1}, nil
		},
		setReadLaterFunc: func(_ context.Context, contentID int, userID int, marked bool, _ int64) (*reactiondomain.Reaction, error) {
			var mark int64
			if marked {
				mark = time.Now().UTC().Unix()
			}
			return &reactiondomain.Reaction{ContentID: contentID, UserID: userID, ReadLaterAt: mark}, nil
		},
		getFunc: func(_ context.Context, contentID int, userID int) (*reactiondomain.Reaction, error) {
			return &reactiondomain.Reaction{ContentID: contentID, UserID: userID}, nil
		},
		totalsFunc: func(context.Context, int) (reactiondomain.Counts, error) {
			return reactiondomain.Counts{Claps: 10, Clappers: 3}, nil
		},
		totalsManyFunc: func(_ context.Context, ids []int) (map[int]reactiondomain.Counts, error) {
			out := make(map[int]reactiondomain.Counts, len(ids))
			for _, id := range ids {
				out[id] = reactiondomain.Counts{Claps: 1, Clappers: 1}
			}
			return out, nil
		},
		listReadLaterFunc: func(context.Context, int, int64, int, int) ([]*reactiondomain.Reaction, error) {
			return nil, nil
		},
		deleteFunc: func(context.Context, int) error {
			return nil
		},
	}
}

func TestService_Clap(t *testing.T) {
	tests := []struct {
		name       string
		contentID  int
		userID     int
		count      int
		lookup     reactiondomain.ContentLookup
		config     reactiondomain.Config
		setupRepo  func(*stubRepo)
		wantErr    error
		wantViewer bool
	}{
		{
			name:       "success - claps and returns summary",
			contentID:  1,
			userID:     2,
			count:      3,
			lookup:     allowContent(99, "post", nil),
			config:     enabledConfig(),
			setupRepo:  func(*stubRepo) {},
			wantErr:    nil,
			wantViewer: true,
		},
		{
			name:      "error - invalid count zero",
			contentID: 1,
			userID:    2,
			count:     0,
			lookup:    allowContent(99, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrInvalidClapCount,
		},
		{
			name:      "error - invalid count over max per request",
			contentID: 1,
			userID:    2,
			count:     11,
			lookup:    allowContent(99, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrInvalidClapCount,
		},
		{
			name:      "error - self clap not allowed",
			contentID: 1,
			userID:    7,
			count:     2,
			lookup:    allowContent(7, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrSelfClapNotAllowed,
		},
		{
			name:      "error - reactions disabled globally",
			contentID: 1,
			userID:    2,
			count:     1,
			lookup:    allowContent(99, "post", nil),
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.Enabled = false
				return cfg
			}(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrReactionsDisabled,
		},
		{
			name:      "error - clap disabled",
			contentID: 1,
			userID:    2,
			count:     1,
			lookup:    allowContent(99, "post", nil),
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.ClapEnabled = false
				return cfg
			}(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrReactionsDisabled,
		},
		{
			name:      "error - post type not allowed",
			contentID: 1,
			userID:    2,
			count:     1,
			lookup:    allowContent(99, "page", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrReactionsDisabled,
		},
		{
			name:      "error - content not found",
			contentID: 1,
			userID:    2,
			count:     1,
			lookup:    allowContent(0, "", reactiondomain.ErrContentNotFound),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrContentNotFound,
		},
		{
			name:      "error - repo failure wraps",
			contentID: 1,
			userID:    2,
			count:     1,
			lookup:    allowContent(99, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(s *stubRepo) {
				s.addClapsFunc = func(context.Context, int, int, int, int) (*reactiondomain.Reaction, error) {
					return nil, errors.New("database error")
				}
			},
			wantErr: errors.New("failed to clap"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			tt.setupRepo(repo)
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(tt.lookup),
				reactiondomain.WithConfig(tt.config),
			)
			summary, err := svc.Clap(context.Background(), tt.contentID, tt.userID, tt.count)
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr.Error())
				return
			}
			require.NoError(t, err)
			require.NotNil(t, summary)
			assert.Equal(t, 10, summary.Claps)
			if tt.wantViewer {
				require.NotNil(t, summary.Viewer)
			}
		})
	}
}

func TestService_SetReadLater(t *testing.T) {
	tests := []struct {
		name      string
		marked    bool
		lookup    reactiondomain.ContentLookup
		config    reactiondomain.Config
		setupRepo func(*stubRepo)
		wantErr   error
		wantMark  bool
	}{
		{
			name:      "success - marks read later",
			marked:    true,
			lookup:    allowContent(99, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   nil,
			wantMark:  true,
		},
		{
			name:      "success - author may mark own post",
			marked:    true,
			lookup:    allowContent(7, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   nil,
			wantMark:  true,
		},
		{
			name:      "success - unmarks idempotently",
			marked:    false,
			lookup:    allowContent(99, "post", nil),
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   nil,
			wantMark:  false,
		},
		{
			name:   "error - read later disabled",
			marked: true,
			lookup: allowContent(99, "post", nil),
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.ReadLaterEnabled = false
				return cfg
			}(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrReactionsDisabled,
		},
		{
			name:   "error - repo failure wraps",
			marked: true,
			lookup: allowContent(99, "post", nil),
			config: enabledConfig(),
			setupRepo: func(s *stubRepo) {
				s.setReadLaterFunc = func(context.Context, int, int, bool, int64) (*reactiondomain.Reaction, error) {
					return nil, errors.New("database error")
				}
			},
			wantErr: errors.New("failed to set read later"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			tt.setupRepo(repo)
			if tt.wantErr == nil {
				mark := tt.marked
				repo.getFunc = func(_ context.Context, contentID int, userID int) (*reactiondomain.Reaction, error) {
					var markAt int64
					if mark {
						markAt = time.Now().UTC().Unix()
					}
					return &reactiondomain.Reaction{ContentID: contentID, UserID: userID, ReadLaterAt: markAt}, nil
				}
			}
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(tt.lookup),
				reactiondomain.WithConfig(tt.config),
			)
			summary, err := svc.SetReadLater(context.Background(), 1, 2, tt.marked)
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr.Error())
				return
			}
			require.NoError(t, err)
			require.NotNil(t, summary)
			require.NotNil(t, summary.Viewer)
			assert.Equal(t, tt.wantMark, summary.Viewer.ReadLater)
		})
	}
}

func TestService_GetSummary(t *testing.T) {
	tests := []struct {
		name       string
		viewerID   int
		lookup     reactiondomain.ContentLookup
		config     reactiondomain.Config
		setupRepo  func(*stubRepo)
		wantErr    error
		wantViewer bool
		wantZero   bool
	}{
		{
			name:       "success - anonymous has no viewer",
			viewerID:   0,
			lookup:     allowContent(99, "post", nil),
			config:     enabledConfig(),
			setupRepo:  func(*stubRepo) {},
			wantErr:    nil,
			wantViewer: false,
		},
		{
			name:       "success - authenticated has viewer",
			viewerID:   2,
			lookup:     allowContent(99, "post", nil),
			config:     enabledConfig(),
			setupRepo:  func(*stubRepo) {},
			wantErr:    nil,
			wantViewer: true,
		},
		{
			name:     "success - hidden counts zero aggregates",
			viewerID: 2,
			lookup:   allowContent(99, "post", nil),
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.ShowCounts = false
				return cfg
			}(),
			setupRepo:  func(*stubRepo) {},
			wantErr:    nil,
			wantViewer: true,
			wantZero:   true,
		},
		{
			name:     "error - disabled",
			viewerID: 0,
			lookup:   allowContent(99, "post", nil),
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.Enabled = false
				return cfg
			}(),
			setupRepo: func(*stubRepo) {},
			wantErr:   reactiondomain.ErrReactionsDisabled,
		},
		{
			name:     "error - totals failure wraps",
			viewerID: 0,
			lookup:   allowContent(99, "post", nil),
			config:   enabledConfig(),
			setupRepo: func(s *stubRepo) {
				s.totalsFunc = func(context.Context, int) (reactiondomain.Counts, error) {
					return reactiondomain.Counts{}, errors.New("database error")
				}
			},
			wantErr: errors.New("failed to get reaction totals"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			tt.setupRepo(repo)
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(tt.lookup),
				reactiondomain.WithConfig(tt.config),
			)
			summary, err := svc.GetSummary(context.Background(), 1, tt.viewerID)
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr.Error())
				return
			}
			require.NoError(t, err)
			if tt.wantViewer {
				require.NotNil(t, summary.Viewer)
			} else {
				assert.Nil(t, summary.Viewer)
			}
			if tt.wantZero {
				assert.Equal(t, 0, summary.Claps)
				assert.Equal(t, 0, summary.Clappers)
			}
		})
	}
}

func TestService_Counts(t *testing.T) {
	tests := []struct {
		name      string
		ids       []int
		config    reactiondomain.Config
		setupRepo func(*stubRepo)
		wantErr   bool
		wantZero  bool
	}{
		{
			name:      "success - empty returns empty",
			ids:       nil,
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   false,
		},
		{
			name:      "success - returns totals",
			ids:       []int{1, 2},
			config:    enabledConfig(),
			setupRepo: func(*stubRepo) {},
			wantErr:   false,
		},
		{
			name: "success - hidden counts zero",
			ids:  []int{1},
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.ShowCounts = false
				return cfg
			}(),
			setupRepo: func(*stubRepo) {},
			wantErr:   false,
			wantZero:  true,
		},
		{
			name:   "error - repo failure wraps",
			ids:    []int{1},
			config: enabledConfig(),
			setupRepo: func(s *stubRepo) {
				s.totalsManyFunc = func(context.Context, []int) (map[int]reactiondomain.Counts, error) {
					return nil, errors.New("database error")
				}
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			tt.setupRepo(repo)
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
				reactiondomain.WithConfig(tt.config),
			)
			counts, err := svc.Counts(context.Background(), tt.ids)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to get reaction counts")
				return
			}
			require.NoError(t, err)
			require.NotNil(t, counts)
			if tt.wantZero && len(tt.ids) > 0 {
				for _, c := range counts {
					assert.Equal(t, 0, c.Claps)
				}
			}
		})
	}
}

func TestService_ListReadLater(t *testing.T) {
	tests := []struct {
		name        string
		rows        []*reactiondomain.Reaction
		cards       map[int]reactiondomain.ContentCard
		projectErr  error
		config      reactiondomain.Config
		wantLen     int
		wantHasMore bool
		wantErr     error
	}{
		{
			name: "success - returns projected items",
			rows: []*reactiondomain.Reaction{
				{ContentID: 3, UserID: 2, ReadLaterAt: 300},
				{ContentID: 2, UserID: 2, ReadLaterAt: 200},
			},
			cards: map[int]reactiondomain.ContentCard{
				3: {ContentID: 3, Slug: "c", Title: "C"},
				2: {ContentID: 2, Slug: "b", Title: "B"},
			},
			config:      enabledConfig(),
			wantLen:     2,
			wantHasMore: false,
		},
		{
			name: "success - drops missing content",
			rows: []*reactiondomain.Reaction{
				{ContentID: 3, UserID: 2, ReadLaterAt: 300},
				{ContentID: 9, UserID: 2, ReadLaterAt: 200},
			},
			cards: map[int]reactiondomain.ContentCard{
				3: {ContentID: 3, Slug: "c", Title: "C"},
			},
			config:      enabledConfig(),
			wantLen:     1,
			wantHasMore: false,
		},
		{
			name:        "success - empty list",
			rows:        nil,
			cards:       map[int]reactiondomain.ContentCard{},
			config:      enabledConfig(),
			wantLen:     0,
			wantHasMore: false,
		},
		{
			name:  "error - disabled",
			rows:  nil,
			cards: map[int]reactiondomain.ContentCard{},
			config: func() reactiondomain.Config {
				cfg := enabledConfig()
				cfg.ReadLaterEnabled = false
				return cfg
			}(),
			wantErr: reactiondomain.ErrReactionsDisabled,
		},
		{
			name: "error - projector failure wraps",
			rows: []*reactiondomain.Reaction{
				{ContentID: 3, UserID: 2, ReadLaterAt: 300},
			},
			cards:      map[int]reactiondomain.ContentCard{},
			projectErr: errors.New("project failed"),
			config:     enabledConfig(),
			wantErr:    errors.New("failed to project read later content"),
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			repo.listReadLaterFunc = func(context.Context, int, int64, int, int) ([]*reactiondomain.Reaction, error) {
				return tt.rows, nil
			}
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
				reactiondomain.WithContentProjector(projectCards(tt.cards, tt.projectErr)),
				reactiondomain.WithConfig(tt.config),
			)
			items, _, hasMore, err := svc.ListReadLater(context.Background(), 2, 0, 0, 50)
			if tt.wantErr != nil {
				require.Error(t, err)
				assert.ErrorContains(t, err, tt.wantErr.Error())
				return
			}
			require.NoError(t, err)
			assert.Len(t, items, tt.wantLen)
			assert.Equal(t, tt.wantHasMore, hasMore)
		})
	}
}

func TestService_ListReadLater_HasMore(t *testing.T) {
	repo := baseStub()
	repo.listReadLaterFunc = func(_ context.Context, _ int, _ int64, _ int, limit int) ([]*reactiondomain.Reaction, error) {
		rows := make([]*reactiondomain.Reaction, 0, limit)
		for i := range limit {
			rows = append(
				rows,
				&reactiondomain.Reaction{ContentID: 100 + i, UserID: 2, ReadLaterAt: int64(1000 - i)},
			)
		}
		return rows, nil
	}
	cards := map[int]reactiondomain.ContentCard{}
	for i := range 50 {
		id := 100 + i
		cards[id] = reactiondomain.ContentCard{ContentID: id, Slug: "s", Title: "t"}
	}
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithContentProjector(projectCards(cards, nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	items, _, hasMore, err := svc.ListReadLater(context.Background(), 2, 0, 0, 2)
	require.NoError(t, err)
	assert.True(t, hasMore)
	assert.Len(t, items, 2)
}

func TestService_DeleteByUserID(t *testing.T) {
	tests := []struct {
		name      string
		setupRepo func(*stubRepo)
		wantErr   bool
	}{
		{
			name:      "success - deletes rows",
			setupRepo: func(*stubRepo) {},
			wantErr:   false,
		},
		{
			name: "error - repo failure wraps",
			setupRepo: func(s *stubRepo) {
				s.deleteFunc = func(context.Context, int) error {
					return errors.New("database error")
				}
			},
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := baseStub()
			tt.setupRepo(repo)
			svc := reactiondomain.NewService(repo)
			err := svc.DeleteByUserID(context.Background(), 7)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "failed to delete reactions by user")
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestService_GetSummary_ViewerLookupFailure(t *testing.T) {
	repo := baseStub()
	repo.getFunc = func(context.Context, int, int) (*reactiondomain.Reaction, error) {
		return nil, errors.New("database error")
	}
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	_, err := svc.GetSummary(context.Background(), 1, 2)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to get viewer reaction")
}

func TestService_MissingLookupFailsClosed(t *testing.T) {
	repo := baseStub()
	svc := reactiondomain.NewService(repo, reactiondomain.WithConfig(enabledConfig()))
	_, err := svc.Clap(context.Background(), 1, 2, 1)
	require.ErrorIs(t, err, reactiondomain.ErrContentNotFound)
	_, err = svc.SetReadLater(context.Background(), 1, 2, true)
	require.ErrorIs(t, err, reactiondomain.ErrContentNotFound)
	_, err = svc.GetSummary(context.Background(), 1, 0)
	require.ErrorIs(t, err, reactiondomain.ErrContentNotFound)
}

func TestService_Clap_CustomCap(t *testing.T) {
	var gotCount int
	var gotMax int
	repo := baseStub()
	repo.addClapsFunc = func(_ context.Context, _ int, _ int, count int, maxClaps int) (*reactiondomain.Reaction, error) {
		gotCount = count
		gotMax = maxClaps
		return &reactiondomain.Reaction{ContentID: 1, UserID: 2, Claps: 1}, nil
	}
	cfg := enabledConfig()
	cfg.MaxClaps = 30
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithConfig(cfg),
	)
	summary, err := svc.Clap(context.Background(), 1, 2, 7)
	require.NoError(t, err)
	require.NotNil(t, summary)
	assert.Equal(t, 7, gotCount)
	assert.Equal(t, 30, gotMax)
	assert.Equal(t, 30, summary.MaxClaps)
}

func TestService_SetReadLater_UnmarkDisallowedPostType(t *testing.T) {
	repo := baseStub()
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "page", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	summary, err := svc.SetReadLater(context.Background(), 1, 2, false)
	require.NoError(t, err)
	require.NotNil(t, summary)
}

func TestService_SetReadLater_DisabledBlocksMark(t *testing.T) {
	cfg := enabledConfig()
	cfg.Enabled = false
	svc := reactiondomain.NewService(
		baseStub(),
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithConfig(cfg),
	)
	_, err := svc.SetReadLater(context.Background(), 1, 2, true)
	require.ErrorIs(t, err, reactiondomain.ErrReactionsDisabled)
}

func TestService_SetReadLater_PostTypeDisallowed(t *testing.T) {
	svc := reactiondomain.NewService(
		baseStub(),
		reactiondomain.WithContentLookup(allowContent(99, "page", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	_, err := svc.SetReadLater(context.Background(), 1, 2, true)
	require.ErrorIs(t, err, reactiondomain.ErrReactionsDisabled)
}

func TestService_SetReadLater_OwnPost(t *testing.T) {
	repo := baseStub()
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(7, "post", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	summary, err := svc.SetReadLater(context.Background(), 1, 7, true)
	require.NoError(t, err)
	require.NotNil(t, summary)
}

func TestService_GetSummary_PostTypeDisallowed(t *testing.T) {
	svc := reactiondomain.NewService(
		baseStub(),
		reactiondomain.WithContentLookup(allowContent(99, "page", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	_, err := svc.GetSummary(context.Background(), 1, 0)
	require.ErrorIs(t, err, reactiondomain.ErrReactionsDisabled)
}

func TestService_ListReadLater_AllDroppedHasMore(t *testing.T) {
	repo := baseStub()
	repo.listReadLaterFunc = func(context.Context, int, int64, int, int) ([]*reactiondomain.Reaction, error) {
		return []*reactiondomain.Reaction{
			{ContentID: 3, UserID: 2, ReadLaterAt: 300},
			{ContentID: 2, UserID: 2, ReadLaterAt: 200},
			{ContentID: 1, UserID: 2, ReadLaterAt: 100},
		}, nil
	}
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithContentProjector(projectCards(map[int]reactiondomain.ContentCard{}, nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	items, next, hasMore, err := svc.ListReadLater(context.Background(), 2, 0, 0, 2)
	require.NoError(t, err)
	assert.True(t, hasMore)
	assert.Empty(t, items)
	assert.Equal(t, int64(200), next.Time)
	assert.Equal(t, 2, next.ContentID)
}

func TestService_ListReadLater_NoProjector(t *testing.T) {
	repo := baseStub()
	repo.listReadLaterFunc = func(context.Context, int, int64, int, int) ([]*reactiondomain.Reaction, error) {
		return []*reactiondomain.Reaction{
			{ContentID: 3, UserID: 2, ReadLaterAt: 300},
		}, nil
	}
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	items, next, hasMore, err := svc.ListReadLater(context.Background(), 2, 0, 0, 50)
	require.NoError(t, err)
	assert.False(t, hasMore)
	assert.Empty(t, items)
	assert.Equal(t, int64(300), next.Time)
	assert.Equal(t, 3, next.ContentID)
}

func TestService_ListReadLater_RepoError(t *testing.T) {
	repo := baseStub()
	repo.listReadLaterFunc = func(context.Context, int, int64, int, int) ([]*reactiondomain.Reaction, error) {
		return nil, errors.New("database error")
	}
	svc := reactiondomain.NewService(
		repo,
		reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
		reactiondomain.WithContentProjector(projectCards(map[int]reactiondomain.ContentCard{}, nil)),
		reactiondomain.WithConfig(enabledConfig()),
	)
	_, _, _, err := svc.ListReadLater(context.Background(), 2, 0, 0, 50)
	require.Error(t, err)
	assert.Contains(t, err.Error(), "failed to list read later")
}

func TestService_ListReadLater_LimitBounds(t *testing.T) {
	tests := []struct {
		name     string
		limit    int
		wantRepo int
		wantErr  bool
	}{
		{
			name:     "success - zero normalizes to fifty",
			limit:    0,
			wantRepo: 51,
			wantErr:  false,
		},
		{
			name:     "success - over one hundred clamps",
			limit:    150,
			wantRepo: 101,
			wantErr:  false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			var gotLimit int
			repo := baseStub()
			repo.listReadLaterFunc = func(_ context.Context, _ int, _ int64, _ int, limit int) ([]*reactiondomain.Reaction, error) {
				gotLimit = limit
				return nil, nil
			}
			svc := reactiondomain.NewService(
				repo,
				reactiondomain.WithContentLookup(allowContent(99, "post", nil)),
				reactiondomain.WithContentProjector(projectCards(map[int]reactiondomain.ContentCard{}, nil)),
				reactiondomain.WithConfig(enabledConfig()),
			)
			_, _, _, err := svc.ListReadLater(context.Background(), 2, 0, 0, tt.limit)
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)
			assert.Equal(t, tt.wantRepo, gotLimit)
		})
	}
}
