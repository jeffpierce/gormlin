package joboutput

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// exactRedactionBytes is the most one job could keep before the per-job guard
// was raised to 1 GiB (ruling gormlin:274). Output up to this size is masked
// the way it always was: each stream whole, in one piece, so a page shows
// exactly those bytes of the whole stream masked. Only output larger than
// that, which was not kept at all before, is masked through a bounded window
// (window.go), with the limits a window has. A test lowers it to reach the
// window on small output.
var exactRedactionBytes int64 = 8 << 20

// exactRedactionLines bounds the lines of an output masked whole, for memory:
// a line costs a row whatever it holds. A job could keep 4,096 before.
const exactRedactionLines = 64 << 10

// maxWholeOutputs is how many masked whole outputs are remembered. Masking
// 8 MiB takes seconds and a read is many pages; each can hold twice
// exactRedactionBytes (the bytes and which of them are masked).
const maxWholeOutputs = 2

// wholeOutput is one job's output masked whole, and the state of the capture
// and its log it was read at.
type wholeOutput struct {
	target   seam.JobTarget
	durable  int64
	finished bool
	size     int64     // the log's, for a finished capture
	modified time.Time // the log's, for a finished capture
	lines    projection
}

func masksWhole(row captureRow) bool {
	return row.durableThrough <= exactRedactionBytes && row.reservedChunks <= exactRedactionLines
}

// wholeProjection is the projection of a page of an output small enough to
// mask whole: every line of the log up to durable, each stream masked in one
// piece from its first byte. It is read and masked once per state of the
// output, not once per page. A running capture's output up to durable does not
// change (the log is only appended to), so durable names its state. A finished
// capture's log is also held against its size, modification time and final
// line end on every page, as closedCoverage holds it: a log that changed or
// lost its end is read again, strictly, and its damage fails the read.
func (s *Store) wholeProjection(ctx context.Context, target seam.JobTarget, w pageWindow) (projection, error) {
	var size int64
	var modified time.Time
	stamped := false
	if w.finished {
		size, modified, stamped = s.logStamp(target)
	}
	s.wholeMu.Lock()
	for _, kept := range s.whole {
		if kept.target == target && kept.durable == w.durable && kept.finished == w.finished &&
			(!w.finished || (stamped && kept.size == size && kept.modified.Equal(modified))) {
			s.wholeMu.Unlock()
			return kept.lines.pageOf(w.through), nil
		}
	}
	s.wholeMu.Unlock()
	began := time.Now()
	all, err := s.projectedSegments(ctx, target, pageWindow{through: w.durable, durable: w.durable, context: w.durable + 1,
		finished: w.finished, required: w.required})
	if err != nil {
		return all, err
	}
	s.log.DebugContext(ctx, "job output masked whole", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "bytes", w.durable,
		"lines", len(all.segments), "finished", w.finished, "remembered", !w.finished || stamped, "elapsed_ms", time.Since(began).Milliseconds())
	if !w.finished || stamped {
		s.wholeMu.Lock()
		kept := s.whole[:0]
		for _, other := range s.whole {
			if other.target != target {
				kept = append(kept, other)
			}
		}
		if len(kept) >= maxWholeOutputs {
			kept = append(kept[:0], kept[len(kept)-maxWholeOutputs+1:]...) // the oldest go
		}
		s.whole = append(kept, wholeOutput{target: target, durable: w.durable, finished: w.finished, size: size, modified: modified, lines: all})
		s.wholeMu.Unlock()
	}
	return all.pageOf(w.through), nil
}

// pageOf is the whole output's projection as a page ending at through sees it:
// the same lines, and next naming the first line at or past the page's end.
func (p projection) pageOf(through int64) projection {
	out := projection{segments: p.segments, gapSeen: p.gapSeen, lastEnd: p.lastEnd, next: -1}
	i := sort.Search(len(p.segments), func(i int) bool { return p.segments[i].start >= through })
	if i < len(p.segments) {
		out.next = p.segments[i].start
	}
	return out
}
