// Package migrations holds the database migrations, embedded in the binary.
//
// Each change is the next numbered file, 000NN_<what>.sql, with a
// "-- +goose Up" and a "-- +goose Down" section. Production only goes forward,
// but every file still has its Down section.
package migrations

import "embed"

// FS holds every migration file.
//
//go:embed *.sql
var FS embed.FS
