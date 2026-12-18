package database

import (
	"database/sql"
	"errors"
	"fmt"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/pkg/modulehost"
)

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
//
// The runner lives in pkg/modulehost so library embedders reuse it without
// importing internal; this stays a thin wrapper preserving the
// ErrUnsupportedDriver behavior existing callers match on.
func MigrateModules(db *sql.DB, driver string, reg *kernel.Registry) error {
	if err := modulehost.MigrateModules(db, driver, reg); err != nil {
		if errors.Is(err, modulehost.ErrUnsupportedDriver) {
			return fmt.Errorf("%w: %w", ErrUnsupportedDriver, err)
		}
		return err
	}
	return nil
}
