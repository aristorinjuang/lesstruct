package reactions

import "context"

// ReactionRepository defines the interface for reaction persistence.
type ReactionRepository interface {
	// AddClaps atomically adds count claps to the reader's row, creating the
	// row when absent, clamping to maxClaps, and returning the stored row.
	AddClaps(
		ctx context.Context,
		contentID int,
		userID int,
		count int,
		maxClaps int,
	) (*Reaction, error)
	// SetReadLater marks or unmarks a post as Read Later, creating the row
	// when absent, and returns the stored row.
	SetReadLater(
		ctx context.Context,
		contentID int,
		userID int,
		marked bool,
		nowUnix int64,
	) (*Reaction, error)
	// Get returns the reader's row, or (nil, nil) when absent.
	Get(
		ctx context.Context,
		contentID int,
		userID int,
	) (*Reaction, error)
	// Totals returns the aggregate claps and the number of clappers for one
	// post. A post with no rows reports zero values.
	Totals(
		ctx context.Context,
		contentID int,
	) (Counts, error)
	// TotalsMany returns aggregates for every requested post ID. Posts with
	// no rows are absent from the map.
	TotalsMany(
		ctx context.Context,
		contentIDs []int,
	) (map[int]Counts, error)
	// ListReadLater returns the reader's marked rows ordered by read_later_at
	// DESC, content_id DESC, starting strictly before (afterTime, afterID)
	// when afterTime > 0. Limit bounds the rows returned.
	ListReadLater(
		ctx context.Context,
		userID int,
		afterTime int64,
		afterContentID int,
		limit int,
	) ([]*Reaction, error)
	// DeleteByUserID removes every reaction row owned by the given user.
	DeleteByUserID(ctx context.Context, userID int) error
}
