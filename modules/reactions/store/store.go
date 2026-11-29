// Package store is the single-source reaction repository: one implementation
// against *sql.DB plus a kernel Dialect, replacing per-driver copies.
// Placeholder rendering comes from the dialect; everything else (columns,
// scans, messages, guards) is driver-agnostic.
package store

import (
	"context"
	"database/sql"
	"fmt"
	"strings"
	"time"

	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
	reactiondomain "github.com/aristorinjuang/lesstruct/modules/reactions/domain"
)

var _ reactiondomain.ReactionRepository = (*Repository)(nil)

func mapRowToDomain(row *ReactionRow) *reactiondomain.Reaction {
	return &reactiondomain.Reaction{
		ContentID:   row.ContentID,
		UserID:      row.UserID,
		Claps:       row.Claps,
		ReadLaterAt: row.ReadLaterAt,
		CreatedAt:   row.CreatedAt,
		UpdatedAt:   row.UpdatedAt,
	}
}

func scanReactionRow(row *sql.Row) (*reactiondomain.Reaction, error) {
	var item ReactionRow
	if err := row.Scan(
		&item.ContentID,
		&item.UserID,
		&item.Claps,
		&item.ReadLaterAt,
		&item.CreatedAt,
		&item.UpdatedAt,
	); err != nil {
		if err == sql.ErrNoRows {
			return nil, nil
		}
		return nil, fmt.Errorf("failed to scan reaction: %w", err)
	}
	return mapRowToDomain(&item), nil
}

// ReactionRow is the storage shape of one reactions row.
type ReactionRow struct {
	ContentID   int
	UserID      int
	Claps       int
	ReadLaterAt int64
	CreatedAt   time.Time
	UpdatedAt   time.Time
}

// Repository implements reactiondomain.ReactionRepository for every driver.
type Repository struct {
	db      *sql.DB
	dialect kerneldatabase.Dialect
}

// placeholders returns a positional placeholder generator: each call renders
// the next bind marker ($1, $2… on PostgreSQL; ? elsewhere), so call order
// matches argument order by construction.
func (r *Repository) placeholders() func() string {
	index := 0
	return func() string {
		marker := r.dialect.Placeholder(index)
		index++
		return marker
	}
}

func (r *Repository) ensureContext(
	ctx context.Context,
) (context.Context, context.CancelFunc) {
	if ctx == nil {
		return context.WithTimeout(context.Background(), 5*time.Second)
	}
	return ctx, func() {}
}

func (r *Repository) selectRow(
	ctx context.Context,
	contentID int,
	userID int,
) (*reactiondomain.Reaction, error) {
	next := r.placeholders()
	row := r.db.QueryRowContext(
		ctx,
		`SELECT content_id, user_id, claps, read_later_at, created_at, updated_at FROM reactions WHERE content_id = `+next()+` AND user_id = `+next(),
		contentID,
		userID,
	)
	return scanReactionRow(row)
}

func (r *Repository) incrementRow(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
	maxClaps int,
) (int64, error) {
	next := r.placeholders()
	result, err := r.db.ExecContext(
		ctx,
		`UPDATE reactions SET claps = CASE WHEN claps + `+next()+` > `+next()+` THEN `+next()+` ELSE claps + `+next()+` END, updated_at = CURRENT_TIMESTAMP WHERE content_id = `+next()+` AND user_id = `+next(),
		count,
		maxClaps,
		maxClaps,
		count,
		contentID,
		userID,
	)
	if err != nil {
		return 0, err
	}
	return result.RowsAffected()
}

func (r *Repository) insertRow(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
	readLaterAt int64,
) error {
	next := r.placeholders()
	_, err := r.db.ExecContext(
		ctx,
		`INSERT INTO reactions (content_id, user_id, claps, read_later_at) VALUES (`+next()+`, `+next()+`, `+next()+`, `+next()+`)`,
		contentID,
		userID,
		count,
		readLaterAt,
	)
	return err
}

// AddClaps atomically adds count claps to the reader's row, creating the row
// when absent, clamping to maxClaps, and returning the stored row.
func (r *Repository) AddClaps(
	ctx context.Context,
	contentID int,
	userID int,
	count int,
	maxClaps int,
) (*reactiondomain.Reaction, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	if err := r.db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("database connection lost: %w", err)
	}
	capped := min(count, maxClaps)
	affected, err := r.incrementRow(ctx, contentID, userID, count, maxClaps)
	if err != nil {
		return nil, fmt.Errorf("failed to add claps: %w", err)
	}
	if affected == 0 {
		if err := r.insertRow(ctx, contentID, userID, capped, 0); err != nil {
			if !r.dialect.IsDuplicateError(err) {
				return nil, fmt.Errorf("failed to insert reaction: %w", err)
			}
			affected, err = r.incrementRow(ctx, contentID, userID, count, maxClaps)
			if err != nil {
				return nil, fmt.Errorf("failed to add claps on retry: %w", err)
			}
			if affected == 0 {
				return nil, fmt.Errorf("failed to add claps: no row affected on retry")
			}
		}
	}
	row, err := r.selectRow(ctx, contentID, userID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("failed to read reaction after clap")
	}
	return row, nil
}

// SetReadLater marks or unmarks a post as Read Later, creating the row when
// marking, and returns the stored row.
func (r *Repository) SetReadLater(
	ctx context.Context,
	contentID int,
	userID int,
	marked bool,
	nowUnix int64,
) (*reactiondomain.Reaction, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	if err := r.db.PingContext(ctx); err != nil {
		return nil, fmt.Errorf("database connection lost: %w", err)
	}
	var value int64
	if marked {
		value = nowUnix
		if value <= 0 {
			value = time.Now().UTC().Unix()
		}
	}
	next := r.placeholders()
	result, err := r.db.ExecContext(
		ctx,
		`UPDATE reactions SET read_later_at = `+next()+`, updated_at = CURRENT_TIMESTAMP WHERE content_id = `+next()+` AND user_id = `+next(),
		value,
		contentID,
		userID,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to set read later: %w", err)
	}
	affected, err := result.RowsAffected()
	if err != nil {
		return nil, fmt.Errorf("failed to get rows affected: %w", err)
	}
	if affected == 0 {
		if !marked {
			return nil, nil
		}
		if err := r.insertRow(ctx, contentID, userID, 0, value); err != nil {
			if !r.dialect.IsDuplicateError(err) {
				return nil, fmt.Errorf("failed to insert reaction: %w", err)
			}
			next := r.placeholders()
			if _, err := r.db.ExecContext(
				ctx,
				`UPDATE reactions SET read_later_at = `+next()+`, updated_at = CURRENT_TIMESTAMP WHERE content_id = `+next()+` AND user_id = `+next(),
				value,
				contentID,
				userID,
			); err != nil {
				return nil, fmt.Errorf("failed to set read later on retry: %w", err)
			}
		}
	}
	row, err := r.selectRow(ctx, contentID, userID)
	if err != nil {
		return nil, err
	}
	if row == nil {
		return nil, fmt.Errorf("failed to read reaction after read later update")
	}
	return row, nil
}

// Get returns the reader's row, or (nil, nil) when absent.
func (r *Repository) Get(
	ctx context.Context,
	contentID int,
	userID int,
) (*reactiondomain.Reaction, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	row, err := r.selectRow(ctx, contentID, userID)
	if err != nil {
		return nil, fmt.Errorf("failed to get reaction: %w", err)
	}
	return row, nil
}

// Totals returns the aggregate claps and clappers for one post.
func (r *Repository) Totals(
	ctx context.Context,
	contentID int,
) (reactiondomain.Counts, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	next := r.placeholders()
	var counts reactiondomain.Counts
	err := r.db.QueryRowContext(
		ctx,
		`SELECT COALESCE(SUM(claps), 0), COALESCE(SUM(CASE WHEN claps > 0 THEN 1 ELSE 0 END), 0) FROM reactions WHERE content_id = `+next(),
		contentID,
	).Scan(&counts.Claps, &counts.Clappers)
	if err != nil {
		return reactiondomain.Counts{}, fmt.Errorf("failed to get reaction totals: %w", err)
	}
	return counts, nil
}

// TotalsMany returns aggregates for every requested post ID.
func (r *Repository) TotalsMany(
	ctx context.Context,
	contentIDs []int,
) (map[int]reactiondomain.Counts, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	out := make(map[int]reactiondomain.Counts, len(contentIDs))
	if len(contentIDs) == 0 {
		return out, nil
	}
	next := r.placeholders()
	marks := make([]string, 0, len(contentIDs))
	args := make([]any, 0, len(contentIDs))
	for _, id := range contentIDs {
		marks = append(
			marks,
			next(),
		)
		args = append(args, id)
	}
	rows, err := r.db.QueryContext(
		ctx,
		`SELECT content_id, COALESCE(SUM(claps), 0), COALESCE(SUM(CASE WHEN claps > 0 THEN 1 ELSE 0 END), 0) FROM reactions WHERE content_id IN (`+strings.Join(
			marks,
			", ",
		)+`) GROUP BY content_id`,
		args...,
	)
	if err != nil {
		return nil, fmt.Errorf("failed to get reaction totals: %w", err)
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var id int
		var item reactiondomain.Counts
		if err := rows.Scan(&id, &item.Claps, &item.Clappers); err != nil {
			return nil, fmt.Errorf("failed to scan reaction totals: %w", err)
		}
		out[id] = item
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating reaction totals: %w", err)
	}
	return out, nil
}

// ListReadLater returns the reader's marked rows ordered by read_later_at
// DESC, content_id DESC.
func (r *Repository) ListReadLater(
	ctx context.Context,
	userID int,
	afterTime int64,
	afterContentID int,
	limit int,
) ([]*reactiondomain.Reaction, error) {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	if limit <= 0 {
		limit = 50
	}
	if limit > 101 {
		limit = 101
	}
	next := r.placeholders()
	var rows *sql.Rows
	var err error
	if afterTime > 0 {
		rows, err = r.db.QueryContext(
			ctx,
			`SELECT content_id, user_id, claps, read_later_at, created_at, updated_at FROM reactions WHERE user_id = `+next()+` AND read_later_at > 0 AND (read_later_at < `+next()+` OR (read_later_at = `+next()+` AND content_id < `+next()+`)) ORDER BY read_later_at DESC, content_id DESC LIMIT `+next(),
			userID,
			afterTime,
			afterTime,
			afterContentID,
			limit,
		)
	} else {
		rows, err = r.db.QueryContext(
			ctx,
			`SELECT content_id, user_id, claps, read_later_at, created_at, updated_at FROM reactions WHERE user_id = `+next()+` AND read_later_at > 0 ORDER BY read_later_at DESC, content_id DESC LIMIT `+next(),
			userID,
			limit,
		)
	}
	if err != nil {
		return nil, fmt.Errorf("failed to list read later: %w", err)
	}
	defer func() { _ = rows.Close() }()
	items := make([]*reactiondomain.Reaction, 0)
	for rows.Next() {
		var item ReactionRow
		if err := rows.Scan(
			&item.ContentID,
			&item.UserID,
			&item.Claps,
			&item.ReadLaterAt,
			&item.CreatedAt,
			&item.UpdatedAt,
		); err != nil {
			return nil, fmt.Errorf("failed to scan reaction: %w", err)
		}
		items = append(items, mapRowToDomain(&item))
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("failed iterating reactions: %w", err)
	}
	return items, nil
}

// DeleteByUserID removes every reaction row owned by the given user.
func (r *Repository) DeleteByUserID(ctx context.Context, userID int) error {
	ctx, cancel := r.ensureContext(ctx)
	defer cancel()
	if err := r.db.PingContext(ctx); err != nil {
		return fmt.Errorf("database connection lost: %w", err)
	}
	next := r.placeholders()
	if _, err := r.db.ExecContext(
		ctx,
		`DELETE FROM reactions WHERE user_id = `+next(),
		userID,
	); err != nil {
		return fmt.Errorf("failed to delete reactions by user id: %w", err)
	}
	return nil
}

// New creates a repository on db speaking dialect. Dialect must be non-nil;
// the composition root resolves it from the driver registry.
func New(db *sql.DB, dialect kerneldatabase.Dialect) *Repository {
	return &Repository{
		db:      db,
		dialect: dialect,
	}
}
