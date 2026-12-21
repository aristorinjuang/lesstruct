package blog

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	contentservice "github.com/aristorinjuang/lesstruct/internal/domain/content"
	kernelcontent "github.com/aristorinjuang/lesstruct/kernel/content"
	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
)

// countTimeout bounds one content scan: the domain port carries no
// context, so each count runs under a short deadline of its own instead
// of an unbounded background context.
const countTimeout = 5 * time.Second

// counterByPostType is the whole-type count seam the counter adapter
// needs from the content service.
type counterByPostType func(ctx context.Context, slug string) (int, error)

// fieldValues decodes one stored custom_fields JSON document; a blank
// or malformed document holds no values.
func fieldValues(raw sql.NullString) map[string]any {
	if !raw.Valid || strings.TrimSpace(raw.String) == "" {
		return nil
	}
	var values map[string]any
	if err := json.Unmarshal([]byte(raw.String), &values); err != nil {
		return nil
	}
	return values
}

// isNonEmptyValue reports whether one stored field value counts as a
// value. Blank strings, empty lists and objects, and JSON null count as
// no value; every other value (including 0 and false) is a value.
func isNonEmptyValue(value any) bool {
	switch v := value.(type) {
	case nil:
		return false
	case string:
		return strings.TrimSpace(v) != ""
	case []any:
		return len(v) > 0
	case map[string]any:
		return len(v) > 0
	default:
		return true
	}
}

// postTypeContentCounter adapts the content service and the content rows
// to the posttypes domain's ContentCounter port. Whole-type counts go
// through the content service's admin-scope Count; per-field value
// counts scan the stored custom_fields JSON, which the content filters
// cannot express ("has any value" is not an equality filter).
type postTypeContentCounter struct {
	countByType counterByPostType
	db          *sql.DB
	dialect     kerneldatabase.Dialect
}

// CountByPostType returns how many content items carry the slug.
func (c *postTypeContentCounter) CountByPostType(slug string) (int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), countTimeout)
	defer cancel()
	return c.countByType(ctx, slug)
}

// CountFieldValues returns, in one scan of the slug's content, how
// many items hold a non-empty value for each field, keyed by field slug.
func (c *postTypeContentCounter) CountFieldValues(slug string) (map[string]int, error) {
	ctx, cancel := context.WithTimeout(context.Background(), countTimeout)
	defer cancel()
	rows, err := c.db.QueryContext(
		ctx,
		`SELECT custom_fields FROM content_items WHERE post_type = `+c.dialect.Placeholder(0),
		slug,
	)
	if err != nil {
		return nil, fmt.Errorf("listing content for field count: %w", err)
	}
	defer func() { _ = rows.Close() }()
	counts := map[string]int{}
	for rows.Next() {
		var raw sql.NullString
		if err := rows.Scan(&raw); err != nil {
			return nil, fmt.Errorf("scanning content custom fields: %w", err)
		}
		for fieldSlug, value := range fieldValues(raw) {
			if isNonEmptyValue(value) {
				counts[fieldSlug]++
			}
		}
	}
	if err := rows.Err(); err != nil {
		return nil, fmt.Errorf("listing content for field count: %w", err)
	}
	return counts, nil
}

// NewPostTypeContentCounter builds the content counter over the content
// service (whole-type counts, admin scope) and the content rows
// (per-field value counts).
func NewPostTypeContentCounter(
	service *contentservice.Service,
	db *sql.DB,
	dialect kerneldatabase.Dialect,
) *postTypeContentCounter {
	return &postTypeContentCounter{
		countByType: func(ctx context.Context, slug string) (int, error) {
			return service.Count(ctx, 0, kernelcontent.ContentFilters{PostType: slug})
		},
		db:      db,
		dialect: dialect,
	}
}
