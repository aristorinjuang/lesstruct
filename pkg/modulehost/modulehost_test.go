package modulehost_test

import (
	"context"
	"database/sql"
	"errors"
	"io/fs"
	"strings"
	"sync"
	"testing"
	"testing/fstest"

	_ "modernc.org/sqlite"

	"github.com/aristorinjuang/lesstruct/kernel"
	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
	"github.com/aristorinjuang/lesstruct/pkg/modulehost"
	_ "github.com/aristorinjuang/lesstruct/pkg/modulehost/sqlite"
	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

type stubMigrator struct {
	name string
	fsys fstest.MapFS
}

func (m *stubMigrator) Name() string {
	return m.name
}

func (m *stubMigrator) Version() string {
	return "test"
}

func (m *stubMigrator) Requires() []string {
	return nil
}

func (m *stubMigrator) Optional() []string {
	return nil
}

func (m *stubMigrator) Init(_ kernel.Kernel) error {
	return nil
}

func (m *stubMigrator) Shutdown() error {
	return nil
}

func (m *stubMigrator) Migrations() fs.FS {
	return m.fsys
}

func newStubMigrator(name, ddl string) *stubMigrator {
	return &stubMigrator{
		name: name,
		fsys: fstest.MapFS{
			"sqlite/000001_test.up.sql":   {Data: []byte(ddl)},
			"sqlite/000001_test.down.sql": {Data: []byte("DROP TABLE IF EXISTS widget;")},
		},
	}
}

func newNestedStubMigrator(name, ddl string) *stubMigrator {
	return &stubMigrator{
		name: name,
		fsys: fstest.MapFS{
			"migrations/sqlite/000001_test.up.sql":   {Data: []byte(ddl)},
			"migrations/sqlite/000001_test.down.sql": {Data: []byte("DROP TABLE IF EXISTS widget;")},
		},
	}
}

func newPostgresOnlyStubMigrator(name, ddl string) *stubMigrator {
	return &stubMigrator{
		name: name,
		fsys: fstest.MapFS{
			"postgresql/000001_test.up.sql":   {Data: []byte(ddl)},
			"postgresql/000001_test.down.sql": {Data: []byte("DROP TABLE IF EXISTS widget;")},
		},
	}
}

func newBothLayoutsStubMigrator(name, rootDDL, nestedDDL string) *stubMigrator {
	return &stubMigrator{
		name: name,
		fsys: fstest.MapFS{
			"sqlite/000001_test.up.sql":              {Data: []byte(rootDDL)},
			"sqlite/000001_test.down.sql":            {Data: []byte("DROP TABLE IF EXISTS widget;")},
			"migrations/sqlite/000001_test.up.sql":   {Data: []byte(nestedDDL)},
			"migrations/sqlite/000001_test.down.sql": {Data: []byte("DROP TABLE IF EXISTS nested_widget;")},
		},
	}
}

func openMemoryDB(t *testing.T) *sql.DB {
	t.Helper()
	db, err := sql.Open("sqlite", ":memory:")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })
	return db
}

func tableExists(t *testing.T, db *sql.DB, table string) bool {
	t.Helper()
	var name string
	err := db.QueryRowContext(
		context.Background(),
		`SELECT name FROM sqlite_master WHERE type='table' AND name=?`,
		table,
	).Scan(&name)
	if err == sql.ErrNoRows {
		return false
	}
	require.NoError(t, err)
	return true
}

func TestMigrationsTable(t *testing.T) {
	tests := []struct {
		name     string
		module   string
		expected string
	}{
		{
			name:     "success - plain name",
			module:   "media",
			expected: "schema_migrations_media",
		},
		{
			name:     "success - hyphenated name normalizes underscores",
			module:   "my-module",
			expected: "schema_migrations_my_module",
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assert.Equal(t, tt.expected, modulehost.MigrationsTable(tt.module))
		})
	}
}

func TestMigrateModules(t *testing.T) {
	tests := []struct {
		name             string
		modules          []kernel.Module
		wantTables       []string
		wantAbsentTables []string
		wantErr          bool
	}{
		{
			name: "success - migrates into per-module table",
			modules: []kernel.Module{
				newStubMigrator("widget", `CREATE TABLE IF NOT EXISTS widget (id INTEGER PRIMARY KEY);`),
			},
			wantTables:       []string{"widget", "schema_migrations_widget"},
			wantAbsentTables: nil,
			wantErr:          false,
		},
		{
			name: "success - migrates a module rooted at migrations/",
			modules: []kernel.Module{
				newNestedStubMigrator("widget", `CREATE TABLE IF NOT EXISTS widget (id INTEGER PRIMARY KEY);`),
			},
			wantTables:       []string{"widget", "schema_migrations_widget"},
			wantAbsentTables: nil,
			wantErr:          false,
		},
		{
			name: "success - a module with no directory for the driver is skipped",
			modules: []kernel.Module{
				newPostgresOnlyStubMigrator("widget", `CREATE TABLE IF NOT EXISTS widget (id INTEGER PRIMARY KEY);`),
			},
			wantTables:       nil,
			wantAbsentTables: []string{"widget", "schema_migrations_widget"},
			wantErr:          false,
		},
		{
			name:             "success - no migrators is a no-op",
			modules:          nil,
			wantTables:       nil,
			wantAbsentTables: nil,
			wantErr:          false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openMemoryDB(t)
			registry := kernel.NewRegistry()
			for _, module := range tt.modules {
				require.NoError(t, registry.Register(module))
			}

			if tt.wantErr {
				require.Error(t, modulehost.MigrateModules(db, "sqlite", registry))
				return
			}
			require.NoError(t, modulehost.MigrateModules(db, "sqlite", registry))
			for _, table := range tt.wantTables {
				assert.True(t, tableExists(t, db, table), "expected table %q", table)
			}
			for _, table := range tt.wantAbsentTables {
				assert.False(t, tableExists(t, db, table), "unexpected table %q", table)
			}

			// Re-running is idempotent (versions already applied).
			require.NoError(t, modulehost.MigrateModules(db, "sqlite", registry))
		})
	}
}

func TestMigrateModules_RootLayoutWins(t *testing.T) {
	db := openMemoryDB(t)
	registry := kernel.NewRegistry()
	require.NoError(t, registry.Register(
		newBothLayoutsStubMigrator(
			"widget",
			`CREATE TABLE IF NOT EXISTS widget (id INTEGER PRIMARY KEY);`,
			`CREATE TABLE IF NOT EXISTS nested_widget (id INTEGER PRIMARY KEY);`,
		),
	))

	require.NoError(t, modulehost.MigrateModules(db, "sqlite", registry))
	assert.True(t, tableExists(t, db, "widget"))
	assert.True(t, tableExists(t, db, "schema_migrations_widget"))
	assert.False(t, tableExists(t, db, "nested_widget"))
}

func TestMigrateModules_HyphenatedName(t *testing.T) {
	db := openMemoryDB(t)
	registry := kernel.NewRegistry()
	require.NoError(t, registry.Register(
		newStubMigrator("my-module", `CREATE TABLE IF NOT EXISTS gadget (id INTEGER PRIMARY KEY);`),
	))

	require.NoError(t, modulehost.MigrateModules(db, "sqlite", registry))
	assert.True(t, tableExists(t, db, "gadget"))
	assert.True(t, tableExists(t, db, "schema_migrations_my_module"))
}

func TestMigrateModules_NilRegistry(t *testing.T) {
	assert.NoError(t, modulehost.MigrateModules(openMemoryDB(t), "sqlite", nil))
}

func TestMigrateModules_TableNameLength(t *testing.T) {
	tests := []struct {
		name    string
		module  string
		wantErr bool
	}{
		{
			name:    "error - 50-char name exceeds the portable table limit",
			module:  strings.Repeat("a", 50),
			wantErr: true,
		},
		{
			name:    "success - 44-char name fits exactly",
			module:  strings.Repeat("b", 44),
			wantErr: false,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			db := openMemoryDB(t)
			registry := kernel.NewRegistry()
			require.NoError(t, registry.Register(
				newStubMigrator(tt.module, `CREATE TABLE IF NOT EXISTS gadget (id INTEGER PRIMARY KEY);`),
			))
			err := modulehost.MigrateModules(db, "sqlite", registry)
			if tt.wantErr {
				require.Error(t, err)
				assert.Contains(t, err.Error(), "exceeds 63 bytes")
				return
			}
			require.NoError(t, err)
			assert.True(t, tableExists(t, db, "gadget"))
			assert.True(t, tableExists(t, db, modulehost.MigrationsTable(tt.module)))
		})
	}
}

func TestMigrateModules_NilDB(t *testing.T) {
	registry := kernel.NewRegistry()
	err := modulehost.MigrateModules(nil, "sqlite", registry)
	require.Error(t, err)
	assert.ErrorIs(t, err, modulehost.ErrNilDatabase)
}

func TestMigrateModules_UnknownDriver(t *testing.T) {
	registry := kernel.NewRegistry()
	err := modulehost.MigrateModules(openMemoryDB(t), "cockroach", registry)
	require.Error(t, err)
	assert.ErrorIs(t, err, modulehost.ErrUnsupportedDriver)
	var unknown *kerneldatabase.UnknownDriverError
	require.ErrorAs(t, err, &unknown)
	assert.Equal(t, "cockroach", unknown.Name)
	assert.Contains(t, unknown.Installed, "sqlite")
	assert.Contains(t, unknown.Installed, "postgres")
	assert.Contains(t, unknown.Installed, "mysql")
}

func TestRegisterDriver(t *testing.T) {
	tests := []struct {
		name         string
		driver       string
		migrationDir string
		factory      modulehost.DriverFactory
		wantErr      bool
	}{
		{
			name:         "error - empty driver is ignored",
			driver:       "",
			migrationDir: "sqlite",
			factory:      nil,
			wantErr:      true,
		},
		{
			name:         "error - nil factory is ignored",
			driver:       "fakedb",
			migrationDir: "fakedb",
			factory:      nil,
			wantErr:      true,
		},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			modulehost.RegisterDriver(tt.driver, tt.migrationDir, tt.factory)
			registry := kernel.NewRegistry()
			err := modulehost.MigrateModules(openMemoryDB(t), "fakedb", registry)
			if tt.wantErr {
				require.Error(t, err)
				assert.ErrorIs(t, err, modulehost.ErrUnsupportedDriver)
				return
			}
			require.NoError(t, err)
		})
	}
}

func TestRegisterDriver_ReplacesEntry(t *testing.T) {
	first := errors.New("first fake driver failure")
	second := errors.New("second fake driver failure")
	var gotTable string
	failing := func(sentinel error) modulehost.DriverFactory {
		return func(_ *sql.DB, table string) (string, migratedb.Driver, error) {
			gotTable = table
			return "", nil, sentinel
		}
	}
	modulehost.RegisterDriver("fakedb", "sqlite", failing(first))
	modulehost.RegisterDriver("fakedb", "sqlite", failing(second))

	db := openMemoryDB(t)
	registry := kernel.NewRegistry()
	require.NoError(t, registry.Register(
		newStubMigrator("widget", `CREATE TABLE IF NOT EXISTS widget (id INTEGER PRIMARY KEY);`),
	))
	err := modulehost.MigrateModules(db, "fakedb", registry)
	require.Error(t, err)
	assert.ErrorIs(t, err, second)
	assert.NotErrorIs(t, err, first)
	assert.Contains(t, err.Error(), `"widget"`)
	assert.Equal(t, "schema_migrations_widget", gotTable)
}

func TestMigrateModules_Concurrent(t *testing.T) {
	db := openMemoryDB(t)
	var wg sync.WaitGroup
	for range 8 {
		wg.Go(func() {
			registry := kernel.NewRegistry()
			_ = modulehost.MigrateModules(db, "sqlite", registry)
			_ = modulehost.MigrateModules(db, "cockroach", registry)
			modulehost.RegisterDriver("concurrent", "concurrent", nil)
		})
	}
	wg.Wait()
	assert.ErrorIs(t, modulehost.MigrateModules(db, "concurrent", kernel.NewRegistry()), modulehost.ErrUnsupportedDriver)
}
