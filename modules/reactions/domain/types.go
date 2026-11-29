package reactions

import (
	"errors"
	"slices"
	"time"
)

const (
	// DefaultMaxClaps is the default cap of claps per reader per post.
	DefaultMaxClaps = 20

	// MaxClapsPerRequest is the maximum claps accepted in a single POST.
	MaxClapsPerRequest = 10
)

var (
	// ErrContentNotFound is returned when the target content item cannot be
	// found. Core translates the content lookup failure to it so the module
	// never imports the content domain.
	ErrContentNotFound = errors.New("reaction target content not found")

	// ErrReactionsDisabled is returned when reactions are disabled globally,
	// per feature, or for the content's post type.
	ErrReactionsDisabled = errors.New("reactions are not enabled for this content")

	// ErrSelfClapNotAllowed is returned when a reader tries to clap their own
	// post. Read Later has no such restriction.
	ErrSelfClapNotAllowed = errors.New("cannot clap your own post")

	// ErrInvalidClapCount is returned when the requested clap count is outside
	// the 1..MaxClapsPerRequest range.
	ErrInvalidClapCount = errors.New("clap count must be between 1 and 10")
)

// Reaction is a reader's record on one content item: how many times they
// clapped and whether they marked it Read Later. One per reader per item.
type Reaction struct {
	ContentID   int       `json:"contentId"`
	UserID      int       `json:"userId"`
	Claps       int       `json:"claps"`
	ReadLaterAt int64     `json:"readLaterAt"`
	CreatedAt   time.Time `json:"createdAt"`
	UpdatedAt   time.Time `json:"updatedAt"`
}

// IsMarked reports whether the Read Later mark is set.
func (r *Reaction) IsMarked() bool {
	return r != nil && r.ReadLaterAt > 0
}

// ViewerState is the authenticated reader's own gesture state on one post.
type ViewerState struct {
	Claps     int  `json:"claps"`
	ReadLater bool `json:"readLater"`
}

// Summary is the API-facing reaction summary for one post. Viewer is nil on
// the public endpoints.
type Summary struct {
	Claps    int          `json:"claps"`
	Clappers int          `json:"clappers"`
	MaxClaps int          `json:"maxClaps"`
	Viewer   *ViewerState `json:"viewer,omitempty"`
}

// Counts is the public aggregate for one post.
type Counts struct {
	Claps    int `json:"claps"`
	Clappers int `json:"clappers"`
}

// ContentInfo is the narrow content projection the clap gate needs: the
// author's user ID (for the self-clap rule) and the post type (for the
// per-type switch).
type ContentInfo struct {
	AuthorID int
	PostType string
}

// ContentCard is the published-content projection the reading list needs.
type ContentCard struct {
	ContentID int    `json:"contentId"`
	Slug      string `json:"slug"`
	Title     string `json:"title"`
	Excerpt   string `json:"excerpt"`
	ImageURL  string `json:"imageUrl"`
	Language  string `json:"language"`
	PostType  string `json:"postType"`
}

// MarkedItem is one reading-list entry: the published card plus the ISO 8601
// mark time.
type MarkedItem struct {
	ContentCard
	MarkedAt time.Time `json:"markedAt"`
}

// ReadLaterKey is the keyset cursor for the reading list: the raw
// read_later_at second plus the content ID tie-breaker, taken from the last
// raw row before unpublished posts are dropped.
type ReadLaterKey struct {
	Time      int64
	ContentID int
}

// Config is the effective reaction configuration after the composition root
// resolves the [reactions] block and the post-type registry.
type Config struct {
	Enabled          bool
	ClapEnabled      bool
	ReadLaterEnabled bool
	MaxClaps         int
	ShowCounts       bool
	PostTypes        []string
}

// IsPostTypeAllowed reports whether reactions apply to the given post type.
// An empty PostTypes list means every type except "page".
func (c Config) IsPostTypeAllowed(postType string) bool {
	if len(c.PostTypes) == 0 {
		return postType != "page"
	}
	return slices.Contains(c.PostTypes, postType)
}

// EffectiveMaxClaps returns the configured cap, falling back to the default
// when unset or non-positive.
func (c Config) EffectiveMaxClaps() int {
	if c.MaxClaps <= 0 {
		return DefaultMaxClaps
	}
	return c.MaxClaps
}
