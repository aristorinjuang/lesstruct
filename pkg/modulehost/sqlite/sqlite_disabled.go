//go:build nosqlite

// Package sqlite is the nosqlite stub: SQLite migration support is compiled
// out (modernc excluded for binary size), so the package registers nothing.
// Deployments needing sqlite use the default build.
package sqlite
