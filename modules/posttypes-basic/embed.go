package posttypesbasic

import "embed"

var (
	//go:embed migrations
	migrationsFS embed.FS
)
