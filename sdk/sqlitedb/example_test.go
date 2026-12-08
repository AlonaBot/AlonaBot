package sqlitedb_test

import (
	"context"
	"database/sql"

	"github.com/AlonaBot/AlonaBot/sdk"
	"github.com/AlonaBot/AlonaBot/sdk/sqlitedb"
)

// ExampleMigrations_backfill preserves older notes while adding searchable titles.
func ExampleMigrations_backfill() {
	p := sdk.NewPlugin()
	sqlitedb.Migrations(p, []sqlitedb.Migration{
		{ID: 1, Up: func(ctx context.Context, tx *sql.Tx) error {
			_, err := tx.ExecContext(ctx, "CREATE TABLE notes (body TEXT NOT NULL)")
			return err
		}},
		{ID: 2, Up: func(ctx context.Context, tx *sql.Tx) error {
			if _, err := tx.ExecContext(ctx, "ALTER TABLE notes ADD COLUMN title TEXT NOT NULL DEFAULT ''"); err != nil {
				return err
			}
			_, err := tx.ExecContext(ctx, "UPDATE notes SET title = substr(body, 1, 40) WHERE title = ''")
			return err
		}},
	})
}
