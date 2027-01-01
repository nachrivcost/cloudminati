package migrations

import (
	"context"
	"database/sql"

	"github.com/pressly/goose/v3"
	"github.com/riverqueue/river/riverdriver/riverdatabasesql"
	"github.com/riverqueue/river/rivermigrate"
)

// riverSchemaVersion is pinned; a River upgrade with new schema adds a migration targeting it.
const riverSchemaVersion = 8

func init() {
	Go = append(Go, goose.NewGoMigration(2, &goose.GoFunc{RunDB: riverUp}, nil))
}

func riverUp(ctx context.Context, db *sql.DB) error {
	m, err := rivermigrate.New(riverdatabasesql.New(db), nil)
	if err != nil {
		return err
	}
	_, err = m.Migrate(ctx, rivermigrate.DirectionUp, &rivermigrate.MigrateOpts{TargetVersion: riverSchemaVersion})
	return err
}
