// Package homes opens the data root's four plain-file homes
// (docs/storage-four-homes-2026-10-27.md). Transcripts are opened by the
// conversation package; the Palace by its own server.
package homes

import (
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/settingsfile"
	"github.com/jeffpierce/gormlin/internal/usagelog"
)

// Homes is one data root's stores. Each is safe for concurrent use.
type Homes struct {
	Files    *filestore.Store   // any other plain file under the root
	Settings *settingsfile.File // settings.json, gormlin.json over it
	Jobs     *jobfiles.Store    // jobs/<id>.json and jobs/<id>.log
	Usage    *usagelog.Log      // usage/<YYYY-MM>.jsonl
}

// Open binds the homes to an absolute data root. Nothing is read until used.
func Open(root string, log *slog.Logger) (*Homes, error) {
	files, err := filestore.New(root, log)
	if err != nil {
		return nil, err
	}
	return &Homes{
		Files:    files,
		Settings: settingsfile.New(files, log),
		Jobs:     jobfiles.New(files, log),
		Usage:    usagelog.New(files, log),
	}, nil
}
