// Package migrations holds the schema migrations, applied in version order by goose.
package migrations

import (
	"embed"

	"github.com/pressly/goose/v3"
)

// SQL contains the SQL migrations. File names follow goose: NNNNN_description.sql.
//
//go:embed *.sql
var SQL embed.FS

// Go lists the migrations written in Go, registered from init in their own files.
var Go []*goose.Migration
