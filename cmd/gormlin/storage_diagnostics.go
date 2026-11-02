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
	"github.com/jeffpierce/gormlin/internal/seam"
)

// storageEntriesBound caps how many directory entries one home counts, so a
// huge folder cannot stall the diagnostics poll. Reaching it is reported.
const storageEntriesBound = 20000

// readStorageDiagnostics reports the data root and each home as it sits on
// disk: a file's size, a folder's entry count. One unreadable home is named in
// place with its cause and never hides the others.
func readStorageDiagnostics(ctx context.Context, l *homes.Homes, store *conversation.Store, palaceDir string) *seam.HostStorageDiagnostics {
	root := l.Files.Root()
	out := &seam.HostStorageDiagnostics{ObservedAt: time.Now().UTC(), DataRoot: root}
	out.Homes = []seam.HostStorageHome{
		homeFolder("Transcripts", root, "transcripts"),
		homeFile("Settings (settings.json)", root, "settings.json"),
		homeFolder("Usage log", root, "usage"),
		homeFolder("Jobs", root, "jobs"),
		homeFile("Window layout", root, "window-layout.json"),
	}
	if palaceDir == "" {
		out.Homes = append(out.Homes, seam.HostStorageHome{Name: "Palace", Kind: seam.HostStorageFolder, Note: "no Palace directory is configured"})
	} else {
		out.Homes = append(out.Homes, homeFolderAt("Palace", palaceDir))
	}
	if journal, err := store.ReadJournalFootprint(ctx); err != nil {
		out.JournalError = err.Error()
	} else {
		frames := journal.Frames
		out.JournalFrames = &frames
	}
	return out
}

func homeFile(name, root, rel string) seam.HostStorageHome {
	path := filepath.Join(root, rel)
	row := seam.HostStorageHome{Name: name, Path: path, Kind: seam.HostStorageFile}
	info, err := os.Stat(path)
	switch {
	case os.IsNotExist(err):
	case err != nil:
		row.Error = err.Error()
	default:
		size, modified := info.Size(), info.ModTime().UTC()
		row.Exists, row.Bytes, row.ModifiedAt = true, &size, &modified
	}
	return row
}

func homeFolder(name, root, rel string) seam.HostStorageHome {
	return homeFolderAt(name, filepath.Join(root, rel))
}

func homeFolderAt(name, path string) seam.HostStorageHome {
	row := seam.HostStorageHome{Name: name, Path: path, Kind: seam.HostStorageFolder}
	dir, err := os.Open(path)
	if os.IsNotExist(err) {
		return row
	}
	if err != nil {
		row.Error = err.Error()
		return row
	}
	defer dir.Close()
	names, err := dir.Readdirnames(storageEntriesBound + 1)
	if err != nil && !errors.Is(err, io.EOF) {
		row.Error = err.Error()
		return row
	}
	entries := min(len(names), storageEntriesBound)
	row.Exists, row.Entries = true, &entries
	if len(names) > storageEntriesBound {
		limit := storageEntriesBound
		row.EntriesTruncatedAt = &limit
	}
	return row
}
