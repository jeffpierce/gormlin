package joboutput

import (
	"crypto/sha256"
	"io"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// hashedLogBytes is the largest log recognised by the SHA-256 of its bytes. It
// covers the log of any output small enough to mask whole (whole_output.go:
// 8 MiB in at most 65,536 lines is under 16 MiB of log). Hashing that much
// takes a few milliseconds a page; a 1 GiB log cannot be hashed for every page.
const hashedLogBytes = 16 << 20

// logState is what a log file was when it was looked at.
type logState struct {
	size     int64
	modified time.Time
	hashed   bool // sum is the SHA-256 of the whole file
	sum      [sha256.Size]byte
}

// same reports whether two looks saw the same log: by its bytes when both
// hashed it, else by its size and modification time.
func (a logState) same(b logState) bool {
	if a.hashed != b.hashed || a.size != b.size {
		return false
	}
	if a.hashed {
		return a.sum == b.sum
	}
	return a.modified.Equal(b.modified)
}

// logState looks at target's log. ok is false when it cannot be read.
func (s *Store) logState(target seam.JobTarget) (state logState, ok bool) {
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return logState{}, false
	}
	path, err := s.files.Path(rel)
	if err != nil {
		return logState{}, false
	}
	file, err := os.Open(path)
	if err != nil {
		return logState{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return logState{}, false
	}
	state = logState{size: info.Size(), modified: info.ModTime()}
	if state.size <= hashedLogBytes {
		sum := sha256.New()
		if n, err := io.Copy(sum, io.LimitReader(file, hashedLogBytes+1)); err != nil || n != state.size {
			return logState{}, false // unreadable, or changing under the read
		}
		state.hashed = true
		copy(state.sum[:], sum.Sum(nil))
	}
	return state, true
}
