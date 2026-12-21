// Package store is the single-source runtime post type repository: one
// implementation against *sql.DB plus a kernel Dialect covering every
// driver. JSON columns (supports, fields, system_fields) are stored as
// text.
package store

import (
	"context"
	"database/sql"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
)

const (
	// postTypeColumns is the stored projection of one post_types row, in scan
	// order.
	postTypeColumns = "slug, name, description, name_id, description_id, supports, fields, system_fields, hidden"
	// mysqlDateTimeLayout is the DATETIME literal MySQL accepts in strict
	// mode: no timezone designator is allowed into a DATETIME column.
	mysqlDateTimeLayout = "2006-01-02 15:04:05"
	// mysqlDialectName is the kernel database dialect name for MySQL
	// (the kernel exposes no exported constant for it).
	mysqlDialectName = "mysql"
)

var (
	// saveColumns are the columns an upsert writes after the slug key, in
	// argument order (the dialect renders placeholders in this order).
	saveColumns = []string{
		"name", "description", "name_id", "description_id",
		"supports", "fields", "system_fields", "hidden", "updated_at",
	}
)

// decodeJSONColumn unmarshals one JSON text column into out; an empty
// column leaves the zero value in place.
func decodeJSONColumn[T any](slug string, column string, raw string, out *T) error {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		return fmt.Errorf("post type %q %s: %w", slug, column, err)
	}
	return nil
}

func scanPostType(row *sql.Rows) (posttype.PostType, error) {
	var pt posttype.PostType
	var supportsRaw, fieldsRaw, systemRaw string
	var hidden int
	if err := row.Scan(
		&pt.Slug,
		&pt.Name,
		&pt.Description,
		&pt.NameID,
		&pt.DescriptionID,
		&supportsRaw,
		&fieldsRaw,
		&systemRaw,
		&hidden,
	); err != nil {
		return posttype.PostType{}, fmt.Errorf("failed to scan post type: %w", err)
	}
	if err := decodeJSONColumn(pt.Slug, "supports", supportsRaw, &pt.Supports); err != nil {
		return posttype.PostType{}, err
	}
	if err := decodeJSONColumn(pt.Slug, "fields", fieldsRaw, &pt.Fields); err != nil {
		return posttype.PostType{}, err
	}
	if err := decodeJSONColumn(pt.Slug, "system_fields", systemRaw, &pt.SystemFields); err != nil {
		return posttype.PostType{}, err
	}
	pt.Hidden = hidden != 0
	pt.Source = posttype.SourceRuntime
	return pt, nil
}

// formatUpdatedAt renders one updated_at value for the dialect's column:
// MySQL DATETIME takes a plain UTC timestamp, while SQLite TEXT and
// PostgreSQL TIMESTAMPTZ carry the RFC3339 offset.
func formatUpdatedAt(dialect kerneldatabase.Dialect, at time.Time) string {
	if dialect.Name() == mysqlDialectName {
		return at.UTC().Format(mysqlDateTimeLayout)
	}
	return at.UTC().Format(time.RFC3339)
}

// Repository implements posttype.PostTypeRepository for every driver.
type Repository struct {
	db      *sql.DB
	dialect kerneldatabase.Dialect
}

var _ posttype.PostTypeRepository = (*Repository)(nil)

// opContext bounds one repository call. The domain port carries no
// context (the registry service is synchronous), so each call runs under
// a short deadline of its own.
func (r *Repository) opContext() (context.Context, context.CancelFunc) {
	return context.WithTimeout(context.Background(), 5*time.Second)
}

func (r *Repository) selectAll(ctx context.Context) ([]posttype.PostType, error) {
	rows, err := r.db.QueryContext(ctx, `SELECT `+postTypeColumns+` FROM post_types ORDER BY slug`)
	if err != nil {
		return nil, err
	}
	defer func() { _ = rows.Close() }()
	out := make([]posttype.PostType, 0)
	for rows.Next() {
		pt, err := scanPostType(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, pt)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return out, nil
}

// List returns every stored post type ordered by slug.
func (r *Repository) List() ([]posttype.PostType, error) {
	ctx, cancel := r.opContext()
	defer cancel()
	out, err := r.selectAll(ctx)
	if err != nil {
		return nil, fmt.Errorf("failed to list post types: %w", err)
	}
	return out, nil
}

// Save inserts or replaces one stored post type.
func (r *Repository) Save(pt posttype.PostType) error {
	ctx, cancel := r.opContext()
	defer cancel()

	supportsJSON, err := json.Marshal(pt.Supports)
	if err != nil {
		return fmt.Errorf("failed to encode post type %q supports: %w", pt.Slug, err)
	}
	fieldsJSON, err := json.Marshal(pt.Fields)
	if err != nil {
		return fmt.Errorf("failed to encode post type %q fields: %w", pt.Slug, err)
	}
	systemJSON, err := json.Marshal(pt.SystemFields)
	if err != nil {
		return fmt.Errorf("failed to encode post type %q system fields: %w", pt.Slug, err)
	}
	hidden := 0
	if pt.Hidden {
		hidden = 1
	}
	query, err := r.dialect.Upsert("post_types", []string{"slug"}, saveColumns)
	if err != nil {
		return fmt.Errorf("failed to build post type upsert: %w", err)
	}
	updatedAt := formatUpdatedAt(r.dialect, time.Now())
	if _, err := r.db.ExecContext(
		ctx,
		query,
		pt.Slug,
		pt.Name,
		pt.Description,
		pt.NameID,
		pt.DescriptionID,
		string(supportsJSON),
		string(fieldsJSON),
		string(systemJSON),
		hidden,
		updatedAt,
	); err != nil {
		return fmt.Errorf("failed to save post type %q: %w", pt.Slug, err)
	}
	return nil
}

// Delete removes one stored post type by slug.
func (r *Repository) Delete(slug string) error {
	ctx, cancel := r.opContext()
	defer cancel()

	if _, err := r.db.ExecContext(
		ctx,
		`DELETE FROM post_types WHERE slug = `+r.dialect.Placeholder(0),
		slug,
	); err != nil {
		return fmt.Errorf("failed to delete post type %q: %w", slug, err)
	}
	return nil
}

// New creates a repository on db speaking dialect. Dialect must be
// non-nil; the composition root resolves it from the driver registry.
func New(db *sql.DB, dialect kerneldatabase.Dialect) *Repository {
	return &Repository{
		db:      db,
		dialect: dialect,
	}
}
