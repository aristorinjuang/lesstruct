package store_test

import (
	"database/sql"
	"io/fs"
	"path/filepath"
	"testing"
	"time"

	"github.com/aristorinjuang/lesstruct/kernel/customfield"
	"github.com/aristorinjuang/lesstruct/kernel/database"
	posttypesbasic "github.com/aristorinjuang/lesstruct/modules/posttypes-basic"
	posttype "github.com/aristorinjuang/lesstruct/modules/posttypes-basic/domain"
	"github.com/aristorinjuang/lesstruct/modules/posttypes-basic/store"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
	_ "modernc.org/sqlite"
)

// setupStoreDB opens a temp SQLite database with the module's real
// sqlite migration applied.
func setupStoreDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", "file:"+filepath.Join(t.TempDir(), "test.db"))
	require.NoError(t, err)
	db.SetMaxOpenConns(1)
	t.Cleanup(func() { _ = db.Close() })

	migration, err := fs.ReadFile(posttypesbasic.New().Migrations(), "sqlite/000001_post_types.up.sql")
	require.NoError(t, err)
	_, err = db.Exec(string(migration))
	require.NoError(t, err)
	return db
}

// sampleType is one fully-populated runtime definition.
func sampleType() posttype.PostType {
	min := 0.0
	max := 99.5
	maxLength := 500
	return posttype.PostType{
		Name:          "Recipe",
		Slug:          "recipe",
		Description:   "Cooked things",
		NameID:        "Resep",
		DescriptionID: "Makanan yang dimasak",
		Supports:      []string{"title", "content"},
		Fields: []customfield.FieldSchema{
			{Name: "Price", Slug: "price", Type: customfield.FieldTypeNumber, Required: true, Min: &min, Max: &max},
			{Name: "Category", Slug: "category", Type: customfield.FieldTypeSelect, Options: []string{"Pastry", "Bread"}},
			{Name: "Notes", Slug: "notes", Type: customfield.FieldTypeTextarea, MaxLength: &maxLength},
		},
		SystemFields: []customfield.FieldSchema{
			{Name: "Internal", Slug: "internal", Type: customfield.FieldTypeText},
		},
		Hidden: true,
	}
}

func TestRepository_SaveListDelete(t *testing.T) {
	tests := []struct {
		name string
		run  func(t *testing.T, repo *store.Repository)
	}{
		{
			name: "success - save then list round-trips the definition",
			run: func(t *testing.T, repo *store.Repository) {
				pt := sampleType()
				require.NoError(t, repo.Save(pt))

				got, err := repo.List()
				require.NoError(t, err)
				require.Len(t, got, 1)
				expected := pt
				expected.Source = posttype.SourceRuntime
				assert.Equal(t, expected, got[0])
			},
		},
		{
			name: "success - save on an existing slug updates in place",
			run: func(t *testing.T, repo *store.Repository) {
				pt := sampleType()
				require.NoError(t, repo.Save(pt))
				pt.Name = "Renamed Recipe"
				pt.Hidden = false
				require.NoError(t, repo.Save(pt))

				got, err := repo.List()
				require.NoError(t, err)
				require.Len(t, got, 1)
				assert.Equal(t, "Renamed Recipe", got[0].Name)
				assert.False(t, got[0].Hidden)
			},
		},
		{
			name: "success - delete removes the row",
			run: func(t *testing.T, repo *store.Repository) {
				require.NoError(t, repo.Save(sampleType()))
				require.NoError(t, repo.Delete("recipe"))

				got, err := repo.List()
				require.NoError(t, err)
				assert.Empty(t, got)
			},
		},
		{
			name: "success - delete of a missing slug is a no-op",
			run: func(t *testing.T, repo *store.Repository) {
				require.NoError(t, repo.Delete("ghost"))
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			repo := store.New(setupStoreDB(t), database.SQLiteDialect())
			tt.run(t, repo)
		})
	}
}

// namedDialect delegates to a real dialect but reports another name, so a
// per-dialect branch can be exercised against the SQLite test database.
type namedDialect struct {
	dialect database.Dialect
	name    string
}

func (d namedDialect) Name() string { return d.name }

func (d namedDialect) Placeholder(index int) string { return d.dialect.Placeholder(index) }

func (d namedDialect) SupportsReturning() bool { return d.dialect.SupportsReturning() }

func (d namedDialect) Upsert(table string, keyColumns, valueColumns []string) (string, error) {
	return d.dialect.Upsert(table, keyColumns, valueColumns)
}

func (d namedDialect) IsDuplicateError(err error) bool { return d.dialect.IsDuplicateError(err) }

func TestRepository_SaveWritesUpdatedAtPerDialect(t *testing.T) {
	tests := []struct {
		name    string
		dialect database.Dialect
		layout  string
		wantErr bool
	}{
		{
			name:    "success - mysql writes a plain DATETIME literal",
			dialect: namedDialect{dialect: database.SQLiteDialect(), name: "mysql"},
			layout:  "2006-01-02 15:04:05",
		},
		{
			name:    "success - postgres writes RFC3339",
			dialect: namedDialect{dialect: database.SQLiteDialect(), name: "postgres"},
			layout:  time.RFC3339,
		},
		{
			name:    "success - sqlite writes RFC3339",
			dialect: database.SQLiteDialect(),
			layout:  time.RFC3339,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupStoreDB(t)
			repo := store.New(db, tt.dialect)

			err := repo.Save(sampleType())
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			var updatedAt string
			require.NoError(t, db.QueryRow(`SELECT CAST(updated_at AS TEXT) FROM post_types WHERE slug = ?`, "recipe").Scan(&updatedAt))
			_, err = time.Parse(tt.layout, updatedAt)
			require.NoError(t, err, "updated_at %q must parse with layout %q", updatedAt, tt.layout)
		})
	}
}

func TestRepository_SaveWritesUpdatedAtWithUTCOffset(t *testing.T) {
	tests := []struct {
		name    string
		wantErr bool
	}{
		{
			name:    "success - updated_at carries the UTC offset",
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupStoreDB(t)
			repo := store.New(db, database.SQLiteDialect())

			err := repo.Save(sampleType())
			if tt.wantErr {
				require.Error(t, err)
				return
			}
			require.NoError(t, err)

			var updatedAt string
			require.NoError(t, db.QueryRow(`SELECT updated_at FROM post_types WHERE slug = ?`, "recipe").Scan(&updatedAt))
			parsed, err := time.Parse(time.RFC3339, updatedAt)
			require.NoError(t, err, "updated_at %q must carry a timezone offset", updatedAt)
			_, offset := parsed.Zone()
			assert.Equal(t, 0, offset)
		})
	}
}

func TestRepository_ListCorruptJSON(t *testing.T) {
	tests := []struct {
		name    string
		seed    string
		wantErr bool
	}{
		{
			name:    "error - corrupt supports JSON",
			seed:    `INSERT INTO post_types (slug, name, supports) VALUES ('broken-supports', 'Broken', 'not json')`,
			wantErr: true,
		},
		{
			name:    "error - corrupt fields JSON",
			seed:    `INSERT INTO post_types (slug, name, supports, fields) VALUES ('broken-fields', 'Broken', '["title"]', 'not json')`,
			wantErr: true,
		},
		{
			name:    "error - corrupt system fields JSON",
			seed:    `INSERT INTO post_types (slug, name, supports, system_fields) VALUES ('broken-system', 'Broken', '["title"]', 'not json')`,
			wantErr: true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupStoreDB(t)
			_, err := db.Exec(tt.seed)
			require.NoError(t, err)

			repo := store.New(db, database.SQLiteDialect())
			_, err = repo.List()

			require.Error(t, err)
		})
	}
}

func TestRepository_OperationsOnClosedDB(t *testing.T) {
	tests := []struct {
		name string
		run  func(repo *store.Repository) error
	}{
		{
			name: "error - list on a closed database",
			run: func(repo *store.Repository) error {
				_, err := repo.List()
				return err
			},
		},
		{
			name: "error - save on a closed database",
			run: func(repo *store.Repository) error {
				return repo.Save(sampleType())
			},
		},
		{
			name: "error - delete on a closed database",
			run: func(repo *store.Repository) error {
				return repo.Delete("recipe")
			},
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := setupStoreDB(t)
			require.NoError(t, db.Close())
			repo := store.New(db, database.SQLiteDialect())

			err := tt.run(repo)

			require.Error(t, err)
		})
	}
}
