//go:build !nosqlite

// Package sqlite registers SQLite migration support with modulehost.
//
// Importing it is a side effect only: the init registers the sqlite driver
// (migration subdir "sqlite") so MigrateModules covers it. The golang-migrate
// sqlite driver pulls in the modernc implementation, so nosqlite builds must
// not import this package — Core's nosqlite file does not, and the sibling
// sqlite_disabled.go keeps the package compiling (empty) under that tag.
package sqlite

import (
	"database/sql"
	"fmt"

	migratedb "github.com/golang-migrate/migrate/v4/database"
	migratesqlite "github.com/golang-migrate/migrate/v4/database/sqlite"

	"github.com/aristorinjuang/lesstruct/pkg/modulehost"
)

// noCloseDriver keeps MigrateModules from closing the shared *sql.DB: the
// migrate sqlite driver's Close closes its handle, which here is the
// caller's pool, not a dedicated connection.
type noCloseDriver struct {
	migratedb.Driver
}

// Close releases nothing.
func (n noCloseDriver) Close() error {
	return nil
}

func sqliteDriver(db *sql.DB, table string) (string, migratedb.Driver, error) {
	dbDriver, err := migratesqlite.WithInstance(db, &migratesqlite.Config{MigrationsTable: table})
	if err != nil {
		return "", nil, fmt.Errorf("failed to create database driver: %w", err)
	}
	return "sqlite", noCloseDriver{Driver: dbDriver}, nil
}

func init() {
	modulehost.RegisterDriver(modulehost.DriverSQLite, modulehost.MigrationSQLite, sqliteDriver)
}
