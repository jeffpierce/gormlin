package joboutput

import (
	"context"
	"crypto/sha256"
	"io"
	"os"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxVerifiedLogs bounds the checks remembered; past it they are all forgotten
// and made again on demand.
const maxVerifiedLogs = 512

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

// verifiedLog is one closed capture's log as it was when it was last checked
// against its job file, and what the check returned.
type verifiedLog struct {
	state    logState
	recorded seam.JobOutputCoverage // the coverage in the job file that was checked
	coverage seam.JobOutputCoverage
	id       uint64 // names this check; a later check of the same target has another
}

// closedCoverage is a closed capture's coverage, checked against its log the
// way every read used to check it (a missing, torn, short or over-long log is
// an error or raises the totals, never a silent pass), but once per state of
// the log file and job file instead of once per page: a read of a large output
// is many pages. A log that cannot be read, or whose last byte is not a line
// end, is checked every time.
//
// A log up to hashedLogBytes is recognised by its bytes, so any change to it,
// anywhere, at any size or time, is checked again. A larger log is recognised
// by its size, modification time and final line end, and that does not see a
// log rewritten in place to the same size with its modification time put
// back: such damage is caught by the read that reaches those lines (every line
// a window returns is decoded and held against its offsets), not by Inspect.
func (s *Store) closedCoverage(ctx context.Context, target seam.JobTarget, row captureRow) (seam.JobOutputCoverage, error) {
	recorded := row.coverage()
	state, stamped := s.logState(target, true)
	if stamped {
		s.verifiedMu.Lock()
		seen, ok := s.verified[target]
		s.verifiedMu.Unlock()
		if ok && seen.state.same(state) && reflect.DeepEqual(seen.recorded, recorded) {
			return seen.coverage, nil
		}
	}
	if _, err := s.fromLog(ctx, target, &row); err != nil {
		s.forgetVerified(target)
		return seam.JobOutputCoverage{}, err
	}
	checked := row.coverage()
	if stamped {
		s.verifiedMu.Lock()
		if s.verified == nil || len(s.verified) >= maxVerifiedLogs {
			s.verified = make(map[seam.JobTarget]verifiedLog)
		}
		s.verifiedSeq++
		s.verified[target] = verifiedLog{state: state, recorded: recorded, coverage: checked, id: s.verifiedSeq}
		s.verifiedMu.Unlock()
	}
	return checked, nil
}

func (s *Store) forgetVerified(target seam.JobTarget) {
	s.verifiedMu.Lock()
	delete(s.verified, target)
	s.verifiedMu.Unlock()
}

// verifiedBytes names the remembered check of target's log, when that check
// recognises the log by its bytes: what was derived from the log under one id
// is still the log's while the id stands.
func (s *Store) verifiedBytes(target seam.JobTarget) (id uint64, ok bool) {
	s.verifiedMu.Lock()
	defer s.verifiedMu.Unlock()
	seen, found := s.verified[target]
	return seen.id, found && seen.state.hashed
}

// logState looks at target's log. ok is false when it cannot be read, and,
// with wholeEnd, when its last byte is not a line end (torn, which the full
// check reports).
func (s *Store) logState(target seam.JobTarget, wholeEnd bool) (state logState, ok bool) {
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
	if wholeEnd && state.size > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], state.size-1); err != nil || last[0] != '\n' {
			return logState{}, false
		}
	}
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
