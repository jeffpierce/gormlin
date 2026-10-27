package main

import (
	"context"
	"database/sql"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

// step imports one domain. run reads that domain's old tables from db and
// writes them through the domain package's own store (never a second copy of
// its file format), replacing each target file it owns, and returns how many
// records it wrote.
type step struct {
	order int // settings and providers first (10), conversations before what points at them
	name  string
	run   func(ctx context.Context, db *sql.DB, store *filestore.Store, log *slog.Logger) (int, error)
}

var steps []step

// register is called from each domain's init() in its own file
// (cmd/gormlin-import/<domain>.go), so domains never edit a shared list.
func register(s step) { steps = append(steps, s) }
