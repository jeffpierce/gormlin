package filestore

import (
	"fmt"
	"os"
	"time"
)

// replaceRetryBudget bounds how long a replace waits for readers of the old file to close it. On Windows a rename
// that replaces a file is refused while any handle on it is open, even one that shares delete; Gormlin's own
// readers that run without their owner's lock (the jobs home's scans and exact reads) hold a handle for the few
// milliseconds of one read, so a replace that collides with one succeeds on a later attempt. A handle held longer
// (another program) still fails the write after the budget, with the attempts in the error.
const replaceRetryBudget = 200 * time.Millisecond

// replaceRetry renames tmp over path (rel names it in logs), retrying while the replace is refused because the old
// file is open. With probe it first checks that no handle refuses delete sharing (replacementSharingProbe);
// blocked is true only when every attempt stopped at that check, so the rename was never entered and the old file
// is untouched. It logs one receipt when it had to wait.
func (s *Store) replaceRetry(tmp, path, rel string, probe bool, afterProbe func()) (blocked bool, err error) {
	started := time.Now()
	delay := time.Millisecond
	renamed := false
	attempts := 0
	for {
		attempts++
		blocked, err = false, nil
		if probe {
			if refused, probeErr := replacementSharingProbe(path); refused {
				blocked, err = !renamed, probeErr
			}
		}
		if err == nil {
			if afterProbe != nil && attempts == 1 {
				afterProbe()
			}
			renamed = true
			err = os.Rename(tmp, path)
			if err != nil && !replaceRefused(err) {
				break // not a sharing refusal: waiting would not help
			}
		}
		if err == nil || time.Since(started)+delay > replaceRetryBudget {
			break
		}
		time.Sleep(delay)
		if delay < 32*time.Millisecond {
			delay *= 2
		}
	}
	if attempts > 1 {
		waited := time.Since(started)
		if err == nil {
			s.log.Info("filestore replace waited for a reader of the old file", "module", "filestore", "path", rel,
				"attempts", attempts, "waited_ms", waited.Milliseconds(), "outcome", "replaced")
		} else {
			s.log.Warn("filestore replace refused while the old file stayed open", "module", "filestore", "path", rel,
				"attempts", attempts, "waited_ms", waited.Milliseconds(), "cause", err.Error(), "effect", "the write fails; the file keeps its old content")
			err = fmt.Errorf("after %d attempts over %d ms: %w", attempts, waited.Milliseconds(), err)
		}
	}
	return blocked, err
}
