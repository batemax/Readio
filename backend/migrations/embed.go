// Package migrations embeds the versioned SQL files used by storage.Migrate.
package migrations

import "embed"

// FS contains sqlite/ and postgres/ migration directories.
//
//go:embed sqlite/*.sql postgres/*.sql
var FS embed.FS
