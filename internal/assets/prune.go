package assets

import (
	"context"
	"io/fs"
	"log/slog"
	"os"
	"path/filepath"
	"regexp"
	"strings"
)

// contentFolder is the name materializeFS gives a bundle: the first 12 hex
// digits of its tree hash.
var contentFolder = regexp.MustCompile(`^[0-9a-f]{12}$`)

// pruneOtherBundles removes every earlier bundle folder and leftover
// materialize-* temp folder under uiRoot, keeping current. Each build writes a
// new folder and only one Gormlin runs per data root, so without this the ui
// folder grows by one bundle per build forever. Other names are left alone.
func pruneOtherBundles(ctx context.Context, log *slog.Logger, uiRoot, current string) {
	entries, err := os.ReadDir(uiRoot)
	if err != nil {
		log.WarnContext(ctx, "assets.prune", "cause", "read_ui_root_failed", "error", err.Error(), "ui_root", uiRoot)
		return
	}
	removed, failed := 0, 0
	var freed int64
	for _, entry := range entries {
		name := entry.Name()
		if !entry.IsDir() || name == current || !(contentFolder.MatchString(name) || strings.HasPrefix(name, "materialize-")) {
			continue
		}
		path := filepath.Join(uiRoot, name)
		size := treeBytes(path)
		if err := os.RemoveAll(path); err != nil {
			failed++
			log.WarnContext(ctx, "assets.prune", "cause", "remove_failed", "error", err.Error(), "folder", path)
			continue
		}
		removed++
		freed += size
	}
	if removed > 0 || failed > 0 {
		log.InfoContext(ctx, "assets.prune", "receipt", true, "removed", removed, "failed", failed, "bytes_freed", freed, "kept", current)
	}
}

func treeBytes(root string) int64 {
	var total int64
	_ = filepath.WalkDir(root, func(_ string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() {
			if info, infoErr := d.Info(); infoErr == nil {
				total += info.Size()
			}
		}
		return nil
	})
	return total
}
