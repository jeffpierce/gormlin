package main

import (
	"context"
	"errors"
	"io"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
)

// storageEntriesBound caps how many directory entries one home counts, so a
// huge folder cannot stall the diagnostics poll. Reaching it is reported.
const storageEntriesBound = 20000

// readStorageDiagnostics reports the data root and each home as it sits on
// disk: a file's size, a folder's entry count. One unreadable home is named in
// place with its cause and never hides the others.
func readStorageDiagnostics(ctx context.Context, l *homes.Homes, store *conversation.Store, palaceDir string) map[string]any {
	root := l.Files.Root()
	out := map[string]any{"observed_at": time.Now().UTC(), "data_root": root}
	rows := []map[string]any{
		homeFolder("Transcripts", root, "transcripts"),
		homeFile("Settings (settings.json)", root, "settings.json"),
		homeFolder("Usage log", root, "usage"),
		homeFolder("Jobs", root, "jobs"),
		homeFile("Window layout", root, "window-layout.json"),
	}
	if palaceDir == "" {
		rows = append(rows, map[string]any{"name": "Palace", "path": "", "kind": "folder", "exists": false, "note": "no Palace directory is configured"})
	} else {
		rows = append(rows, homeFolderAt("Palace", palaceDir))
	}
	out["homes"] = rows
	if journal, err := store.ReadJournalFootprint(ctx); err != nil {
		out["journal_error"] = err.Error()
	} else {
		out["journal_frames"] = journal.Frames
	}
	return out
}

func homeFile(name, root, rel string) map[string]any {
	path := filepath.Join(root, rel)
	row := map[string]any{"name": name, "path": path, "kind": "file"}
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
		row["exists"] = false
	case err != nil:
		row["error"] = err.Error()
	default:
		row["exists"], row["bytes"], row["modified_at"] = true, info.Size(), info.ModTime().UTC()
	}
	return row
}

func homeFolder(name, root, rel string) map[string]any {
	return homeFolderAt(name, filepath.Join(root, rel))
}

func homeFolderAt(name, path string) map[string]any {
	row := map[string]any{"name": name, "path": path, "kind": "folder"}
	dir, err := os.Open(path)
	if os.IsNotExist(err) {
		row["exists"] = false
		return row
	}
	if err != nil {
		row["error"] = err.Error()
		return row
	}
	defer dir.Close()
	names, err := dir.Readdirnames(storageEntriesBound + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		row["error"] = err.Error()
		return row
	}
	row["exists"] = true
	row["entries"] = min(len(names), storageEntriesBound)
	if len(names) > storageEntriesBound {
		row["entries_truncated_at"] = storageEntriesBound
	}
	return row
}
