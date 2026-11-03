package filestore

import (
	"errors"
	"fmt"
	"os"
	"runtime"
	"syscall"
	"time"
)

// replaceWait bounds how long a whole-file replace waits for another handle on
// the old file to close. Windows refuses to rename over a file that any handle
// has open (a Gormlin reader of that file, an indexer, a virus scanner) until
// it closes, and readers hold a file only for one read. Witnessed 2026-11-02: a
// goal's completion accounting read its file while the same operation's next
// request saved its usage membership, and the save failed.
const replaceWait = 2 * time.Second

// replace renames tmp over path, waiting out a brief open handle on path.
func (s *Store) replace(tmp, path, rel string) error {
	start := time.Now()
	pause := time.Millisecond
	for tries := 1; ; tries++ {
		err := os.Rename(tmp, path)
		waited := time.Since(start)
		if err == nil {
			if tries > 1 {
				s.log.Info("filestore replace waited for an open handle", "module", "filestore", "path", rel,
					"tries", tries, "waited_ms", waited.Milliseconds())
			}
			return nil
		}
		if !heldOpen(err) {
			return err
		}
		if waited >= replaceWait {
			s.log.Warn("filestore replace gave up on an open handle", "module", "filestore", "path", rel,
				"tries", tries, "waited_ms", waited.Milliseconds(), "cause", err.Error())
			return fmt.Errorf("%w (still open elsewhere after %d tries over %s)", err, tries, waited.Round(time.Millisecond))
		}
		time.Sleep(pause)
		pause = min(pause*2, 50*time.Millisecond)
	}
}

// heldOpen reports Windows' refusal to replace a file another handle has open:
// ERROR_ACCESS_DENIED (5) or ERROR_SHARING_VIOLATION (32).
func heldOpen(err error) bool {
	if runtime.GOOS != "windows" {
		return false
	}
	var errno syscall.Errno
	return errors.As(err, &errno) && (errno == 5 || errno == 32)
}
