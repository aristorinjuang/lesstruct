package reactions

import (
	"context"
	"fmt"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel"
)

func defaultConfig() Config {
	return Config{
		Enabled:          true,
		ClapEnabled:      true,
		ReadLaterEnabled: true,
		MaxClaps:         DefaultMaxClaps,
		ShowCounts:       true,
	}
}

func normalizeLimit(limit int) int {
	if limit <= 0 {
		return 50
	}
	if limit > 100 {
		return 100
	}
	return limit
}

// ContentLookup resolves a content ID to its clap-gate facts. Core satisfies
// it with a closure over the content service (which the module cannot
// import); a missing item maps to ErrContentNotFound.
type ContentLookup func(ctx context.Context, contentID int) (ContentInfo, error)

// ContentProjector resolves content IDs to their published cards. IDs the
// projector cannot find (drafts, deleted posts) are absent from the map.
type ContentProjector func(ctx context.Context, contentIDs []int) (map[int]ContentCard, error)

// Option configures a Service at construction time.
type Option func(*Service)

// WithContentLookup attaches the content gate for claps and summaries.
// Without it every content-scoped call fails closed.
func WithContentLookup(lookup ContentLookup) Option {
	return func(s *Service) {
		s.lookup = lookup
	}
}

// WithContentProjector attaches the published-card projector for the reading
// list. Without it the list is always empty.
func WithContentProjector(projector ContentProjector) Option {
	return func(s *Service) {
		s.projector = projector
	}
}

// WithConfig attaches the effective reaction configuration. Without it the
// service uses the enabled default with DefaultMaxClaps.
func WithConfig(cfg Config) Option {
	return func(s *Service) {
		s.config = cfg
	}
}

// Service handles reaction business logic.
type Service struct {
	repo      ReactionRepository
	lookup    ContentLookup
	projector ContentProjector
	config    Config
}

var _ kernel.UserCleaner = (*Service)(nil)

func (s *Service) lookupContent(
	ctx context.Context,
	contentID int,
) (ContentInfo, error) {
	if s.lookup == nil {
		return ContentInfo{}, ErrContentNotFound
	}
	info, err := s.lookup(ctx, contentID)
	if err != nil {
		return ContentInfo{}, err
	}
	return info, nil
}

func (s *Service) checkClapGate(info ContentInfo) error {
	if !s.config.Enabled || !s.config.ClapEnabled {
		return ErrReactionsDisabled
	}
	if !s.config.IsPostTypeAllowed(info.PostType) {
		return ErrReactionsDisabled
	}
	return nil
}

func (s *Service) checkReadLaterGate(info ContentInfo) error {
	if !s.config.Enabled || !s.config.ReadLaterEnabled {
		return ErrReactionsDisabled
	}
	if !s.config.IsPostTypeAllowed(info.PostType) {
		return ErrReactionsDisabled
	}
	return nil
}

func (s *Service) checkSummaryGate(info ContentInfo) error {
	if !s.config.Enabled {
		return ErrReactionsDisabled
	}
	if !s.config.IsPostTypeAllowed(info.PostType) {
		return ErrReactionsDisabled
	}
	return nil
}

func (s *Service) buildSummary(
	ctx context.Context,
	contentID int,
	viewerUserID int,
) (*Summary, error) {
	totals, err := s.repo.Totals(ctx, contentID)
	if err != nil {
		return nil, fmt.Errorf("failed to get reaction totals: %w", err)
	}
	summary := &Summary{
		Claps:    totals.Claps,
		Clappers: totals.Clappers,
		MaxClaps: s.config.EffectiveMaxClaps(),
	}
	if !s.config.ShowCounts {
		summary.Claps = 0
		summary.Clappers = 0
	}
	if viewerUserID > 0 {
		row, err := s.repo.Get(ctx, contentID, viewerUserID)
		if err != nil {
			return nil, fmt.Errorf("failed to get viewer reaction: %w", err)
		}
		viewer := &ViewerState{}
		if row != nil {
			viewer.Claps = row.Claps
			viewer.ReadLater = row.ReadLaterAt > 0
		}
		summary.Viewer = viewer
	}
	return summary, nil
}

// Clap adds count claps to the reader's row, capped per reader per post.
func (s *Service) Clap(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
) (*Summary, error) {
	if count < 1 || count > MaxClapsPerRequest {
		return nil, ErrInvalidClapCount
	}
	info, err := s.lookupContent(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if err := s.checkClapGate(info); err != nil {
		return nil, err
	}
	if info.AuthorID != 0 && info.AuthorID == userID {
		return nil, ErrSelfClapNotAllowed
	}
	if _, err := s.repo.AddClaps(
		ctx,
		contentID,
		userID,
		count,
		s.config.EffectiveMaxClaps(),
	); err != nil {
		return nil, fmt.Errorf("failed to clap: %w", err)
	}
	return s.buildSummary(ctx, contentID, userID)
}

// SetReadLater marks or unmarks a post as Read Later.
func (s *Service) SetReadLater(
	ctx context.Context,
	contentID int,
	userID int,
	marked bool,
) (*Summary, error) {
	info, err := s.lookupContent(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if marked {
		if err := s.checkReadLaterGate(info); err != nil {
			return nil, err
		}
	}
	var nowUnix int64
	if marked {
		nowUnix = time.Now().UTC().Unix()
	}
	if _, err := s.repo.SetReadLater(ctx, contentID, userID, marked, nowUnix); err != nil {
		return nil, fmt.Errorf("failed to set read later: %w", err)
	}
	return s.buildSummary(ctx, contentID, userID)
}

// GetSummary returns the aggregate plus, when viewerUserID > 0, the viewer's
// own state. Viewer is nil for anonymous callers.
func (s *Service) GetSummary(
	ctx context.Context,
	contentID int,
	viewerUserID int,
) (*Summary, error) {
	info, err := s.lookupContent(ctx, contentID)
	if err != nil {
		return nil, err
	}
	if err := s.checkSummaryGate(info); err != nil {
		return nil, err
	}
	return s.buildSummary(ctx, contentID, viewerUserID)
}

// Counts returns aggregates for every requested post ID.
func (s *Service) Counts(
	ctx context.Context,
	contentIDs []int,
) (map[int]Counts, error) {
	if len(contentIDs) == 0 {
		return map[int]Counts{}, nil
	}
	totals, err := s.repo.TotalsMany(ctx, contentIDs)
	if err != nil {
		return nil, fmt.Errorf("failed to get reaction counts: %w", err)
	}
	if !s.config.ShowCounts {
		zeroed := make(map[int]Counts, len(totals))
		for id := range totals {
			zeroed[id] = Counts{}
		}
		return zeroed, nil
	}
	return totals, nil
}

// ListReadLater returns the reader's reading list newest-first with keyset
// pagination on (read_later_at DESC, content_id DESC). Entries whose content
// the projector cannot find are dropped. Next is the cursor for the following
// page, taken from the last raw row before projection, so a page with
// hasMore never ends without a cursor even when every card is dropped.
func (s *Service) ListReadLater(
	ctx context.Context,
	userID int,
	afterTime int64,
	afterContentID int,
	limit int,
) ([]MarkedItem, ReadLaterKey, bool, error) {
	if !s.config.Enabled || !s.config.ReadLaterEnabled {
		return nil, ReadLaterKey{}, false, ErrReactionsDisabled
	}
	limit = normalizeLimit(limit)
	rows, err := s.repo.ListReadLater(ctx, userID, afterTime, afterContentID, limit+1)
	if err != nil {
		return nil, ReadLaterKey{}, false, fmt.Errorf("failed to list read later: %w", err)
	}
	hasMore := len(rows) > limit
	if hasMore {
		rows = rows[:limit]
	}
	if len(rows) == 0 {
		return []MarkedItem{}, ReadLaterKey{}, false, nil
	}
	var next ReadLaterKey
	last := rows[len(rows)-1]
	next = ReadLaterKey{
		Time:      last.ReadLaterAt,
		ContentID: last.ContentID,
	}
	ids := make([]int, 0, len(rows))
	for _, row := range rows {
		ids = append(
			ids,
			row.ContentID,
		)
	}
	cards := map[int]ContentCard{}
	if s.projector != nil {
		cards, err = s.projector(ctx, ids)
		if err != nil {
			return nil, ReadLaterKey{}, false, fmt.Errorf("failed to project read later content: %w", err)
		}
	}
	items := make([]MarkedItem, 0, len(rows))
	for _, row := range rows {
		card, ok := cards[row.ContentID]
		if !ok {
			continue
		}
		items = append(
			items,
			MarkedItem{
				ContentCard: card,
				MarkedAt:    time.Unix(row.ReadLaterAt, 0).UTC(),
			},
		)
	}
	return items, next, hasMore, nil
}

// DeleteByUserID removes every reaction row owned by the given user.
func (s *Service) DeleteByUserID(ctx context.Context, userID int) error {
	if err := s.repo.DeleteByUserID(ctx, userID); err != nil {
		return fmt.Errorf("failed to delete reactions by user: %w", err)
	}
	return nil
}

// NewService creates a reaction Service on the given repository. The content
// seams default to closed (missing content) and the config defaults to
// enabled; the composition root attaches the live seams via options.
func NewService(
	repo ReactionRepository,
	opts ...Option,
) *Service {
	s := &Service{
		repo:   repo,
		config: defaultConfig(),
	}
	for _, opt := range opts {
		opt(s)
	}
	return s
}
