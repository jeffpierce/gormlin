package storagesweep

import (
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// leftoverTempAge is how old an interrupted write's temporary file must be before it is removed: a write in
// progress is seconds old, so anything a day old is what a crash or an antivirus lock left behind.
const leftoverTempAge = 24 * time.Hour

// removeLeftoverTemps removes the temporary files an interrupted write left in jobs/archive/, the folder this pass
// moves command jobs into (the archive time stamp is written there by the same kind of write): a hidden name
// (leading dot) ending in .tmp, older than a day. It looks at that one folder and nothing else, never at a name
// without both marks, and logs one INFO with the count when it removed any. The pass calls it only while
// auto-archive is on; transcript folders are not touched.
func (p *pass) removeLeftoverTemps() {
	root := p.s.cfg.Files.Root()
	removed, failed := 0, 0
	var firstErr error
	for _, dir := range []string{filepath.Join(root, filepath.FromSlash(jobfiles.ArchiveFolder))} {
		entries, err := os.ReadDir(dir)
		if err != nil {
			continue // a folder that is not there has nothing to clean
		}
		for _, entry := range entries {
			name := entry.Name()
			if p.ctx.Err() != nil {
				return
			}
			if entry.IsDir() || !strings.HasPrefix(name, ".") || !strings.HasSuffix(name, ".tmp") {
				continue
			}
			info, err := entry.Info()
			if err != nil || p.now.Sub(info.ModTime()) < leftoverTempAge {
				continue
			}
			if err := os.Remove(filepath.Join(dir, name)); err != nil {
				failed++
				if firstErr == nil {
					firstErr = err
				}
				continue
			}
			removed++
		}
	}
	if removed > 0 {
		p.s.cfg.Log.Info("storage sweep removed leftover temporary files", "module", "storage", "receipt", true, "trigger", p.trigger, "removed", removed, "failed", failed)
	}
	if firstErr != nil {
		p.s.cfg.Log.Warn("storage sweep could not remove a leftover temporary file", "module", "storage", "failed", failed, "cause", firstErr.Error(), "effect", "tried again next pass")
	}
}
