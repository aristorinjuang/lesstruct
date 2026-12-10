// Package slim pins the modulehost slim default: without importing the
// sqlite subpackage, the sqlite driver is unsupported. This package
// deliberately does not blank-import pkg/modulehost/sqlite, so a regression
// that registers sqlite (or modernc) from the base package fails here.
package slim_test

import (
	"database/sql"
	"testing"

	_ "github.com/jackc/pgx/v5/stdlib"

	"github.com/aristorinjuang/lesstruct/kernel"
	"github.com/aristorinjuang/lesstruct/pkg/modulehost"
	"github.com/stretchr/testify/assert"
	"github.com/stretchr/testify/require"
)

func TestSlimDefaultOmitsSQLite(t *testing.T) {
	db, err := sql.Open("pgx", "postgres://127.0.0.1:1/lesstruct?sslmode=disable")
	require.NoError(t, err)
	t.Cleanup(func() { _ = db.Close() })

	err = modulehost.MigrateModules(db, "sqlite", kernel.NewRegistry())
	require.Error(t, err)
	assert.ErrorIs(t, err, modulehost.ErrUnsupportedDriver)
}
