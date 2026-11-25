package conversation

import (
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// build reads every retained transcript of both homes once and indexes the
// command id of each admission line and work decision fact and the operation
// id of each terminal result line. Lines appended
// while it runs are indexed by appendLineLocked as well, so it never needs to
// see them. A transcript it cannot read is marked unread; a home it cannot
// list leaves the index unusable, and lookups then read every transcript as
// they did before the index, so the same damage refuses the same commands.
func (x *workCommandIndex) build() {
	defer close(x.ready)
	started := time.Now()
	x.mu.Lock()
	x.building = true
	x.mu.Unlock()
	var transcripts, compressed, unread int
	var bytesRead int64
	err := func() error {
		for _, home := range []struct {
			dir      string
			optional bool
		}{{x.root, false}, {filepath.Join(x.root, archiveFolder), true}} {
			entries, err := os.ReadDir(home.dir)
			if errors.Is(err, os.ErrNotExist) && home.optional {
				continue
			}
			if err != nil {
				return fmt.Errorf("list transcript home: %w", err)
			}
			for _, entry := range entries {
				id, keep, nameErr := retainedTranscriptName(entry, home.dir)
				if nameErr != nil {
					return nameErr
				}
				if !keep {
					continue
				}
				transcripts++
				read, gz, readErr := x.indexTranscript(string(id), filepath.Join(home.dir, transcriptFileName(string(id))))
				bytesRead += read
				if gz {
					compressed++
				}
				if readErr != nil {
					unread++
					x.markUnread(string(id), readErr.Error(), true)
					slog.Default().Warn("work command index could not read a transcript", "module", string(seam.ModuleConversation),
						"conversation_id", id, "cause", readErr.Error(), "effect", "every work command lookup reads this transcript directly until the next start")
				}
			}
		}
		return nil
	}()
	x.mu.Lock()
	x.building = false
	x.forgotten = map[string]bool{}
	x.unusable = err
	ids, operations := 0, 0
	for key := range x.names {
		if key.operation {
			operations++
		} else {
			ids++
		}
	}
	x.mu.Unlock()
	if err != nil {
		slog.Default().Warn("work command index not built", "module", string(seam.ModuleConversation), "root", x.root, "cause", err.Error(),
			"elapsed_ms", time.Since(started).Milliseconds(), "effect", "each work command lookup reads every retained transcript until the next start")
		return
	}
	slog.Default().Info("work command index built", "module", string(seam.ModuleConversation), "transcripts", transcripts,
		"compressed_archived", compressed, "ids", ids, "operations", operations, "unread_transcripts", unread, "bytes_read", bytesRead,
		"elapsed_ms", time.Since(started).Milliseconds())
}

