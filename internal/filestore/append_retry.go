package filestore

import (
	"fmt"
	"os"
	"time"
)

// appendRetryBudget bounds how long an append waits for another handle on its
// file to close. On Windows an open for write is refused outright while a handle
// holds the file without sharing writes (a reader in another program, a scanner,
// an antivirus filter); the usage log hit exactly that on 2026-11-29 and five
// finished turns lost their lines (gormlin_bugs:434). The budget matches
// replaceRetryBudget (replace_retry.go): long enough for a short reader, short
// enough that a file someone really holds still reports.
const appendRetryBudget = 200 * time.Millisecond

// openForAppend opens path for an append, retrying while the open is refused
// with a Windows sharing or lock violation. Only the open is retried: nothing was
// written, so a retry can never duplicate or tear a line. A success after a wait
// logs the attempt count; an exhausted wait logs the refusal and returns the
// cause with the attempts it made.
func (s *Store) openForAppend(rel, path string) (*os.File, error) {
	started := time.Now()
	delay := time.Millisecond
	attempts := 0
	for {
		attempts++
		file, err := os.OpenFile(path, os.O_CREATE|os.O_RDWR, 0o600)
		if err == nil {
			if attempts > 1 {
				s.log.Info("filestore append waited for another handle on the file", "module", "filestore", "path", rel,
					"attempts", attempts, "waited_ms", time.Since(started).Milliseconds(), "outcome", "opened")
			}
			return file, nil
		}
		if !appendRefused(err) {
			return nil, err // not a sharing refusal: waiting would not help
		}
		if time.Since(started)+delay > appendRetryBudget {
			waited := time.Since(started)
			s.log.Warn("filestore append refused while another handle kept the file", "module", "filestore", "path", rel,
				"attempts", attempts, "waited_ms", waited.Milliseconds(), "cause", err.Error(),
				"effect", "the line is not written")
			return nil, fmt.Errorf("after %d attempts over %d ms: %w", attempts, waited.Milliseconds(), err)
		}
		time.Sleep(delay)
		if delay < 32*time.Millisecond {
			delay *= 2
		}
	}
}
