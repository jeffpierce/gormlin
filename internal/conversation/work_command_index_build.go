package conversation

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// build snapshots retained names only. Exact command and operation postings are
// read from each pinned transcript on demand; startup never streams transcript bodies.
func (x *workCommandIndex) build() {
	defer close(x.ready)
	started := time.Now()
	x.mu.Lock()
	x.building = true
	x.mu.Unlock()
	var count int
	var err error
	for i, dir := range transcriptHomes(x.root) {
		entries, readErr := os.ReadDir(dir)
		if errors.Is(readErr, os.ErrNotExist) && i > 0 {
			continue
		}
		if readErr != nil {
			err = fmt.Errorf("list transcript home: %w", readErr)
			break
		}
		for _, entry := range entries {
			id, keep, nameErr := retainedTranscriptName(entry, dir)
			if nameErr != nil {
				err = nameErr
				break
			}
			if keep {
				x.mu.Lock()
				x.transcripts = append(x.transcripts, string(id))
				x.mu.Unlock()
				count++
			}
		}
		if err != nil {
			break
		}
	}
	x.mu.Lock()
	x.building, x.unusable = false, err
	x.mu.Unlock()
	if err != nil {
		slog.Default().Warn("work command index not built", "module", string(seam.ModuleConversation), "root", x.root,
			"cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds(), "effect", "exact work lookup refuses because retained transcript homes could not be enumerated")
		return
	}
	slog.Default().Info("work command index built", "module", string(seam.ModuleConversation), "transcripts", count,
		"transcript_bytes_read", 0, "lines_decoded", 0, "elapsed_ms", time.Since(started).Milliseconds())
}
