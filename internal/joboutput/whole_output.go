package joboutput

import (
	"context"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// exactRedactionBytes is the most one job could keep before the per-job guard
// was raised to 1 GiB (ruling gormlin:274). Output up to this size is masked
// the way it always was: each stream in one piece, so a page shows exactly
// those bytes of the whole stream masked. Only output larger than that, which
// was not kept at all before, is masked through a bounded window (window.go),
// with the limits a window has. A test lowers it to reach the window on small
// output.
var exactRedactionBytes int64 = 8 << 20

// exactRedactionLines bounds the lines of an output masked whole, for memory:
// a line costs a row whatever it holds. A job could keep 4,096 before.
const exactRedactionLines = 64 << 10

// maxWholeOutputs is how many masked whole outputs are remembered. Masking
// 8 MiB takes over a second and a read is many pages; each remembered output
// can hold twice exactRedactionBytes (bytes and mask). The optional Windows
// text view additionally keeps decoded bytes and a byte-width map. Its cache
// key is separate, so raw bridge and evidence readers cannot see that view.
const maxWholeOutputs = 2

// wholeState is the state of a capture and its log that a masked whole output
// was read at. The remembered output is used only while every part still holds.
type wholeState struct {
	durable int64
	// finished: the capture closed with nothing unobserved, and check names
	// the remembered check of its log (closedCoverage), which recognises the
	// log by its bytes. Any change to the log is a new check.
	finished bool
	check    uint64
	// running: the capture is live in this process. Its log is only appended
	// to, so the output up to durable is the same at every later look.
	running bool
	// Otherwise the capture ended without closing, and log is its log's bytes.
	log logState
}

func (a wholeState) same(b wholeState) bool {
	return a.durable == b.durable && a.finished == b.finished && a.check == b.check && a.running == b.running && a.log.same(b.log)
}

// wholeOutput is one job's output masked whole and the state it was read at.
type wholeOutput struct {
	target            seam.JobTarget
	decodeWindowsText bool
	state             wholeState
	lines             projection
}

func masksWhole(row captureRow) bool {
	return row.durableThrough <= exactRedactionBytes && row.reservedChunks <= exactRedactionLines
}

// wholeProjection is the projection of a page of an output small enough to
// mask whole: every line of the log up to durable, each stream masked in one
// piece (a stream that follows unretained output is masked as a fragment, as
// in a window). It is read and masked once per state of the output, not once
// per page, and a page is cut from the remembered lines only while the log
// they were decoded from is known to be the same bytes (wholeState). A log
// that changed in any way is read again, and its damage fails the read as it
// did when every page read the log. When the log's state cannot be named
// (unreadable, torn, or too large to hash), nothing is remembered and every
// page reads it.
func (s *Store) wholeProjection(ctx context.Context, target seam.JobTarget, w pageWindow) (projection, error) {
	state := wholeState{durable: w.durable, finished: w.finished}
	known := true
	switch {
	case s.liveCapture(target) != nil: // also the moment between closing and leaving the live set
		state.running = true
	case w.finished:
		state.check, known = s.verifiedBytes(target)
	default:
		state.log, known = s.logState(target, false)
		known = known && state.log.hashed
	}
	if known {
		s.wholeMu.Lock()
		for _, kept := range s.whole {
			if kept.target == target && kept.decodeWindowsText == w.decodeWindowsText && kept.state.same(state) {
				s.wholeMu.Unlock()
				return kept.lines.pageOf(w.through), nil
			}
		}
		s.wholeMu.Unlock()
	}
	began := time.Now()
	all, err := s.projectedSegments(ctx, target, pageWindow{through: w.durable, durable: w.durable, context: w.durable + 1,
		finished: w.finished, required: w.required, decodeWindowsText: w.decodeWindowsText})
	if err != nil {
		return all, err
	}
	s.log.DebugContext(ctx, "job output masked whole", "job_id", target.JobID, "job_attempt_id", target.JobAttemptID, "bytes", w.durable,
		"lines", len(all.segments), "finished", w.finished, "running", state.running, "remembered", known, "elapsed_ms", time.Since(began).Milliseconds())
	if known {
		s.wholeMu.Lock()
		kept := s.whole[:0]
		for _, other := range s.whole {
			if other.target != target || other.decodeWindowsText != w.decodeWindowsText {
				kept = append(kept, other)
			}
		}
		if len(kept) >= maxWholeOutputs {
			kept = append(kept[:0], kept[len(kept)-maxWholeOutputs+1:]...) // the oldest go
		}
		s.whole = append(kept, wholeOutput{target: target, decodeWindowsText: w.decodeWindowsText, state: state, lines: all})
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
