package storage

import (
	"context"
	"database/sql"
	"fmt"
	"io/fs"

	"github.com/pressly/goose/v3"
)

// Migrate applies pending SQL migrations from the selected database directory.
// The caller opens the database and supplies an FS rooted at migrations/.
// Startup must stop if this function returns an error.
func Migrate(ctx context.Context, db *sql.DB, driver string, migrations fs.FS) error {
	var dialect goose.Dialect
	switch driver {
	case "sqlite":
		dialect = goose.DialectSQLite3
	case "postgres":
		dialect = goose.DialectPostgres
	default:
		return fmt.Errorf("unsupported database driver %q", driver)
	}
	if db == nil || migrations == nil {
		return fmt.Errorf("database and migration filesystem are required")
	}

	files, err := fs.Sub(migrations, driver)
	if err != nil {
		return fmt.Errorf("open %s migrations: %w", driver, err)
	}
	provider, err := goose.NewProvider(dialect, db, files)
	if err != nil {
		return fmt.Errorf("create migration provider: %w", err)
	}
	if _, err := provider.Up(ctx); err != nil {
		return fmt.Errorf("apply %s migrations: %w", driver, err)
	}
	return nil
}
