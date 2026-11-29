package joboutput

import (
	"context"
	"os"
	"reflect"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxVerifiedLogs bounds the checks remembered; past it they are all forgotten
// and made again on demand.
const maxVerifiedLogs = 512

// verifiedLog is one closed capture's log as it was when it was last checked
// against its job file, and what the check returned.
type verifiedLog struct {
	size     int64
	modified time.Time
	recorded seam.JobOutputCoverage // the coverage in the job file that was checked
	coverage seam.JobOutputCoverage
}

// closedCoverage is a closed capture's coverage, checked against its log the
// way every read used to check it (a missing, torn, short or over-long log is
// an error or raises the totals, never a silent pass), but once per state of
// the log file and job file instead of once per page: a read of a large output
// is many pages. A log that cannot be stat'ed, or whose last byte is not a line
// end, is checked every time.
//
// What the remembered check does not see: a log rewritten in place to the same
// size with its modification time put back. A torn end is caught here by its
// last byte; damage elsewhere is caught by the read that reaches those lines
// (every line a page returns is decoded and held against its offsets), not by
// Inspect.
func (s *Store) closedCoverage(ctx context.Context, target seam.JobTarget, row captureRow) (seam.JobOutputCoverage, error) {
	recorded := row.coverage()
	size, modified, stamped := s.logStamp(target)
	if stamped {
		s.verifiedMu.Lock()
		seen, ok := s.verified[target]
		s.verifiedMu.Unlock()
		if ok && seen.size == size && seen.modified.Equal(modified) && reflect.DeepEqual(seen.recorded, recorded) {
			return seen.coverage, nil
		}
	}
	if _, err := s.fromLog(ctx, target, &row); err != nil {
		return seam.JobOutputCoverage{}, err
	}
	checked := row.coverage()
	if stamped {
		s.verifiedMu.Lock()
		if s.verified == nil || len(s.verified) >= maxVerifiedLogs {
			s.verified = make(map[seam.JobTarget]verifiedLog)
		}
		s.verified[target] = verifiedLog{size: size, modified: modified, recorded: recorded, coverage: checked}
		s.verifiedMu.Unlock()
	}
	return checked, nil
}

func (s *Store) logStamp(target seam.JobTarget) (size int64, modified time.Time, ok bool) {
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return 0, time.Time{}, false
	}
	path, err := s.files.Path(rel)
	if err != nil {
		return 0, time.Time{}, false
	}
	file, err := os.Open(path)
	if err != nil {
		return 0, time.Time{}, false
	}
	defer file.Close()
	info, err := file.Stat()
	if err != nil {
		return 0, time.Time{}, false
	}
	if info.Size() > 0 {
		var last [1]byte
		if _, err := file.ReadAt(last[:], info.Size()-1); err != nil || last[0] != '\n' {
			return 0, time.Time{}, false // torn, or unreadable: the full check says which
		}
	}
	return info.Size(), info.ModTime(), true
}
