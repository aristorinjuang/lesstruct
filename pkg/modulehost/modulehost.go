// Package modulehost runs versioned migrations for Lesstruct Tier 1 Go
// modules on behalf of programs that import Lesstruct as a library.
//
// A host keeps one kernel.Registry per site, registers that site's generated
// modules, runs InitAll, then calls MigrateModules with the site's *sql.DB.
// Each module implementing kernel.Migrator versions independently in its own
// schema_migrations_<module> table (see MigrationsTable), so modules
// install, upgrade, and disable without touching the core sequence or each
// other. A module with no migration subdir for the active driver is skipped.
//
// The base package ships the postgres and mysql drivers. SQLite is opt-in:
// blank-import the sqlite subpackage to register it. Core's default build
// does so; nosqlite builds (modernc compiled out) do not.
//
// Importing this package registers the database/sql drivers "postgres"
// (lib/pq, via golang-migrate) and "mysql" (go-sql-driver) in the
// embedder's binary. Hosts using pgx (sql name "pgx") are unaffected, but a
// host that registers "postgres" itself will panic on the duplicate.
package modulehost

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"io/fs"
	"path"
	"slices"
	"strings"
	"sync"

	"github.com/golang-migrate/migrate/v4"
	migratedb "github.com/golang-migrate/migrate/v4/database"
	"github.com/golang-migrate/migrate/v4/database/mysql"
	"github.com/golang-migrate/migrate/v4/database/postgres"
	iofs "github.com/golang-migrate/migrate/v4/source/iofs"

	"github.com/aristorinjuang/lesstruct/kernel"
	kerneldatabase "github.com/aristorinjuang/lesstruct/kernel/database"
)

const (
	// DriverPostgres is the DB_DRIVER value for PostgreSQL.
	DriverPostgres = "postgres"
	// DriverMySQL is the DB_DRIVER value for MySQL.
	DriverMySQL = "mysql"
	// DriverSQLite is the DB_DRIVER value for SQLite.
	DriverSQLite = "sqlite"

	// MigrationPostgres is the migration subdir holding PostgreSQL files.
	// It differs from the driver name.
	MigrationPostgres = "postgresql"
	// MigrationMySQL is the migration subdir holding MySQL files.
	MigrationMySQL = "mysql"
	// MigrationSQLite is the migration subdir holding SQLite files.
	MigrationSQLite = "sqlite"

	// maxTableNameBytes bounds version-tracking table names to the portable
	// limit: PostgreSQL truncates identifiers silently at 63 bytes, which
	// would merge two modules' version rows. MySQL stops at 64.
	maxTableNameBytes = 63
)

var (
	// ErrUnsupportedDriver reports a MigrateModules driver with no registered
	// migration support. It wraps a kernel UnknownDriverError naming the
	// driver and the installed set so the fix is obvious.
	ErrUnsupportedDriver = errors.New("modulehost: unsupported database driver")
	// ErrNilDatabase reports a MigrateModules call with a nil *sql.DB.
	ErrNilDatabase = errors.New("modulehost: nil database")

	mu      sync.RWMutex
	drivers = map[string]driverEntry{
		DriverPostgres: {
			migrationDir: MigrationPostgres,
			newDriver:    postgresDriver,
		},
		DriverMySQL: {
			migrationDir: MigrationMySQL,
			newDriver:    mysqlDriver,
		},
	}
)

type driverEntry struct {
	migrationDir string
	newDriver    DriverFactory
}

// postgresDriver builds the migrate driver instance for one module's version
// table on postgres. The driver is bound to one dedicated connection built
// with WithConnection (never WithInstance): MigrateModules releases it with
// Close, and WithConnection leaves the shared *sql.DB alone, so closing is
// safe. WithInstance would pin the connection and closing it would close the
// shared handle too.
func postgresDriver(db *sql.DB, table string) (string, migratedb.Driver, error) {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return "", nil, fmt.Errorf("failed to create database driver: %w", err)
	}
	dbDriver, err := postgres.WithConnection(context.Background(), conn, &postgres.Config{MigrationsTable: table})
	if err != nil {
		_ = conn.Close()
		return "", nil, fmt.Errorf("failed to create database driver: %w", err)
	}
	return "postgres", dbDriver, nil
}

func mysqlDriver(db *sql.DB, table string) (string, migratedb.Driver, error) {
	conn, err := db.Conn(context.Background())
	if err != nil {
		return "", nil, fmt.Errorf("failed to create database driver: %w", err)
	}
	dbDriver, err := mysql.WithConnection(context.Background(), conn, &mysql.Config{MigrationsTable: table})
	if err != nil {
		_ = conn.Close()
		return "", nil, fmt.Errorf("failed to create database driver: %w", err)
	}
	return "mysql", dbDriver, nil
}

// migrationRoot finds a module's driver directory for one database
// driver: at the root of its file system, the way Core's own modules
// expose it, or under migrations/, the way an embedded migrations
// directory exposes it. A module with neither has no migrations for this
// driver and reads as empty.
func migrationRoot(migrations fs.FS, dir string) (string, error) {
	for _, root := range []string{dir, path.Join("migrations", dir)} {
		info, err := fs.Stat(migrations, root)
		if err != nil {
			if errors.Is(err, fs.ErrNotExist) {
				continue
			}
			return "", fmt.Errorf("failed to inspect migration source: %w", err)
		}
		if info.IsDir() {
			return root, nil
		}
	}
	return "", nil
}

func installedDriversLocked() []string {
	names := make([]string, 0, len(drivers))
	for name := range drivers {
		names = append(names, name)
	}
	slices.Sort(names)
	return names
}

func migrateModule(
	db *sql.DB,
	dir string,
	newDriver DriverFactory,
	module kernel.Migrator,
) error {
	migrations := module.Migrations()
	if migrations == nil {
		return nil
	}
	root, err := migrationRoot(migrations, dir)
	if err != nil {
		return err
	}
	if root == "" {
		return nil
	}

	table := MigrationsTable(module.Name())
	if len(table) > maxTableNameBytes {
		return fmt.Errorf(
			"module %q migration table %q exceeds %d bytes and would collide after identifier truncation",
			module.Name(),
			table,
			maxTableNameBytes,
		)
	}
	dbName, dbDriver, err := newDriver(db, table)
	if err != nil {
		return err
	}

	sub, err := fs.Sub(migrations, root)
	if err != nil {
		return fmt.Errorf("failed to create migration source: %w", err)
	}

	srcDriver, err := iofs.New(sub, ".")
	if err != nil {
		return fmt.Errorf("failed to create migration source: %w", err)
	}

	m, err := migrate.NewWithInstance(
		"iofs",
		srcDriver,
		dbName,
		dbDriver,
	)
	if err != nil {
		return fmt.Errorf("failed to create migrate instance: %w", err)
	}

	// Close releases the dedicated connection the factories checked out
	// (postgres/mysql) and the migration source. The sqlite driver is
	// wrapped so Close is a no-op there: closing it would close the shared
	// *sql.DB. ErrNoChange is not a failure.
	upErr := m.Up()
	if errors.Is(upErr, migrate.ErrNoChange) {
		upErr = nil
	}
	srcErr, dbErr := m.Close()
	if upErr != nil {
		return fmt.Errorf("failed to run migrations: %w", errors.Join(upErr, srcErr, dbErr))
	}
	return errors.Join(srcErr, dbErr)
}

// DriverFactory builds the migrate driver instance for one module's version
// table. It reports the database name migrate.NewWithInstance expects plus
// the driver bound to table.
type DriverFactory func(db *sql.DB, table string) (string, migratedb.Driver, error)

// MigrationsTable renders the version-tracking table for a module. Names are
// slug-safe (lowercase, hyphens), so replacing hyphens is the only
// normalization needed. Names longer than 44 bytes exceed the 63-byte
// portable limit MigrateModules enforces; keep generated module names short.
func MigrationsTable(name string) string {
	return "schema_migrations_" + strings.ReplaceAll(name, "-", "_")
}

// RegisterDriver adds migration support for driver: migrationDir selects the
// subdir inside every module's migration FS, and newDriver builds the migrate
// driver instance bound to one module's version table. The sqlite subpackage
// registers itself through here; hosts with their own driver do the same.
// Re-registering a driver name replaces its entry. Empty names and nil
// factories are ignored so a bad registration can never panic a later run.
func RegisterDriver(driver, migrationDir string, newDriver DriverFactory) {
	if driver == "" || migrationDir == "" || newDriver == nil {
		return
	}
	mu.Lock()
	defer mu.Unlock()
	drivers[driver] = driverEntry{
		migrationDir: migrationDir,
		newDriver:    newDriver,
	}
}

// MigrateModules runs pending migrations for every Migrator in reg, after
// the core migrations. Each module versions independently in its own
// schema_migrations_<module> table, so modules install, upgrade, and disable
// without touching the core sequence or each other. A module with no
// migration subdir for the active driver is skipped. Both layouts are
// accepted: the driver directory at the root of the module's migration
// filesystem, or under migrations/.
//
// Module migrations must be idempotent for upgrades (CREATE TABLE IF NOT
// EXISTS): pre-module installs already carry the tables from the core
// sequence they were extracted from.
func MigrateModules(db *sql.DB, driver string, reg *kernel.Registry) error {
	if reg == nil {
		return nil
	}
	if db == nil {
		return ErrNilDatabase
	}
	mu.RLock()
	entry, ok := drivers[driver]
	installed := installedDriversLocked()
	mu.RUnlock()
	if !ok {
		return fmt.Errorf(
			"%w: %w",
			ErrUnsupportedDriver,
			&kerneldatabase.UnknownDriverError{Name: driver, Installed: installed},
		)
	}
	for _, module := range kernel.Capabilities[kernel.Migrator](reg) {
		if err := migrateModule(db, entry.migrationDir, entry.newDriver, module); err != nil {
			return fmt.Errorf("module %q migrations: %w", module.Name(), err)
		}
	}
	return nil
}
