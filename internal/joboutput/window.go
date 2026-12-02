package joboutput

import (
	"context"
	"errors"
	"fmt"
	"sort"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// redactionContextBytes is how much of a stream is read on each side of a
// page, so a credential that starts before the page or ends after it is still
// recognised whole. It is counted per stream, in that stream's own bytes:
// stdout and stderr share one offset space, and any amount of one can lie
// between two pieces of the other. It is far longer than any pattern the
// redactor knows (a PEM key block is a few KiB). Output small enough to mask
// whole is not read through this window at all (whole_output.go).
const redactionContextBytes = 256 << 10

// pageWindow is what one page asks of the log.
type pageWindow struct {
	cursor, through int64 // the page
	durable         int64 // where the covered output ends
	context         int64 // how much of each returned stream is read on each side of the page
	// finished is a closed capture with nothing unobserved: its log is
	// complete, so a final line without its line end is damage and fails the
	// read. required says the log must exist. A capture still running can be
	// read in the middle of an append; its unfinished last line is passed over.
	finished, required bool
	decodeWindowsText  bool
}

// projection is the part of one job's log a page needs.
type projection struct {
	// segments holds, in offset order: for each stream the page returns, the
	// end of what that stream wrote before the cursor; the lines from the
	// cursor to through; then what those streams wrote next. All masked. Only
	// the lines that start before through are the page's to return.
	segments []segmentRow
	gapSeen  bool  // output missing between two lines read
	lastEnd  int64 // where the last line read ends; 0 when none was read
	next     int64 // start of the first line at or past through; -1 when the log ends first
}

// rawLine is a log line kept undecoded while it may still become context.
type rawLine struct {
	start, end int64
	raw        []byte
}

// streamTail keeps the newest lines of one stream, at least limit bytes of them.
type streamTail struct {
	lines []rawLine
	bytes int64
	cut   bool // an older line of this stream was let go
}

func (t *streamTail) push(line rawLine, limit int64) {
	t.lines = append(t.lines, line)
	t.bytes += line.end - line.start
	for len(t.lines) > 1 && t.bytes-(t.lines[0].end-t.lines[0].start) >= limit {
		t.bytes -= t.lines[0].end - t.lines[0].start
		t.lines[0] = rawLine{}
		t.lines = t.lines[1:]
		t.cut = true
	}
}

// projectedSegments reads what a page at [cursor, through) needs from target's
// log, clipped at durable, in one sequential pass. Lines before the cursor are
// passed by their head alone (lineSpan) and only the tail of each stream is
// kept, undecoded, until the page shows which streams it returns; the pass
// then goes on past the page until each of those streams has its context or
// the log, the covered output or the retained run ends. Memory is the page
// plus the context of two streams, whatever the job retained. Logs remain
// original bytes; only the returned projection is masked.
func (s *Store) projectedSegments(ctx context.Context, target seam.JobTarget, w pageWindow) (projection, error) {
	cursor, through, durable := w.cursor, w.through, w.durable
	out := projection{segments: make([]segmentRow, 0), next: -1}
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return out, err
	}
	before := map[seam.JobOutputSource]*streamTail{}
	ahead := map[seam.JobOutputSource]int64{} // context still wanted after the page, per stream it returns
	cutAll := false                           // output before the page was not retained: no stream is known from its first byte
	var page []segmentRow
	read := s.files.ReadJSONL
	if w.finished {
		read = func(rel string, visit func([]byte) error) error { return s.readLogAt(rel, w.required, visit) }
	}
	err = read(rel, func(raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		start, end, source, ok := lineSpan(raw)
		var line logLine
		decoded := false
		if !ok {
			if err := decodeLine(raw, &line); err != nil {
				return err
			}
			start, end, source, decoded = line.Start, line.End, line.Source, true
		}
		if start < out.lastEnd || end <= start || (source != seam.JobStdout && source != seam.JobStderr) {
			return outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		if start >= durable {
			return errPageFull
		}
		gap := start != out.lastEnd
		out.gapSeen = out.gapSeen || gap
		if start >= through && out.next < 0 {
			out.next = start
		}
		if start >= through && (gap || !wantsMore(ahead)) {
			return errPageFull // nothing is joined across unretained output, and nobody needs more
		}
		out.lastEnd = end
		if end <= cursor {
			if gap {
				clear(before) // what came before unretained output is context for nothing after it
				cutAll = true
			}
			tail := before[source]
			if tail == nil {
				tail = &streamTail{}
				before[source] = tail
			}
			tail.push(rawLine{start: start, end: end, raw: append([]byte(nil), raw...)}, w.context)
			return nil
		}
		if start >= through && ahead[source] <= 0 {
			return nil // a stream the page does not return, or one that has its context
		}
		if !decoded {
			if err := decodeLine(raw, &line); err != nil {
				return err
			}
		}
		segment, err := segmentOf(line, start, end, source, durable)
		if err != nil {
			return err
		}
		segment.gapBefore = gap
		page = append(page, segment)
		if start < through {
			ahead[source] = w.context
		} else {
			ahead[source] -= end - start
		}
		return nil
	})
	if err != nil && !errors.Is(err, errPageFull) {
		return out, fmt.Errorf("joboutput: read %s: %w", rel, err)
	}
	cut := map[seam.JobOutputSource]bool{seam.JobStdout: cutAll, seam.JobStderr: cutAll}
	for source, tail := range before {
		if _, returned := ahead[source]; !returned {
			continue
		}
		cut[source] = cut[source] || tail.cut
		for _, kept := range tail.lines {
			var line logLine
			if err := decodeLine(kept.raw, &line); err != nil {
				return out, fmt.Errorf("joboutput: read %s: %w", rel, err)
			}
			segment, err := segmentOf(line, kept.start, kept.end, source, durable)
			if err != nil {
				return out, fmt.Errorf("joboutput: read %s: %w", rel, err)
			}
			out.segments = append(out.segments, segment)
		}
	}
	sort.Slice(out.segments, func(i, j int) bool { return out.segments[i].start < out.segments[j].start })
	out.segments = append(out.segments, page...)
	redactSegments(out.segments, cut)
	if w.decodeWindowsText {
		projectWindowsText(out.segments, cut)
	}
	return out, nil
}

func wantsMore(ahead map[seam.JobOutputSource]int64) bool {
	for _, wanted := range ahead {
		if wanted > 0 {
			return true
		}
	}
	return false
}

// segmentOf checks a decoded line against the offsets and stream its head gave
// (the context was sorted by them) and clips it at durable.
func segmentOf(line logLine, start, end int64, source seam.JobOutputSource, durable int64) (segmentRow, error) {
	if line.Start != start || line.End != end || int64(len(line.Data)) != end-start || line.Source != source ||
		(line.Source != seam.JobStdout && line.Source != seam.JobStderr) {
		return segmentRow{}, outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
	}
	clipped := min(end, durable)
	return segmentRow{start: start, end: clipped, source: line.Source, data: line.Data[:clipped-start]}, nil
}

// lineSpan reads the offsets and stream of a log line from its head,
// {"start":N,"end":M,"source":"stdout", which is how a logLine is written. ok
// is false for anything else, and the caller decodes the whole line instead.
func lineSpan(raw []byte) (start, end int64, source seam.JobOutputSource, ok bool) {
	rest, ok := cutPrefix(raw, `{"start":`)
	if !ok {
		return 0, 0, "", false
	}
	if start, rest, ok = leadingInt(rest); !ok {
		return 0, 0, "", false
	}
	if rest, ok = cutPrefix(rest, `,"end":`); !ok {
		return 0, 0, "", false
	}
	if end, rest, ok = leadingInt(rest); !ok {
		return 0, 0, "", false
	}
	if rest, ok = cutPrefix(rest, `,"source":"`); !ok {
		return 0, 0, "", false
	}
	for _, known := range []seam.JobOutputSource{seam.JobStdout, seam.JobStderr} {
		if after, found := cutPrefix(rest, string(known)+`",`); found && len(after) > 0 {
			return start, end, known, true
		}
	}
	return 0, 0, "", false
}

func cutPrefix(raw []byte, prefix string) ([]byte, bool) {
	if len(raw) < len(prefix) || string(raw[:len(prefix)]) != prefix {
		return raw, false
	}
	return raw[len(prefix):], true
}

// leadingInt reads a non-negative decimal of at most 18 digits.
func leadingInt(raw []byte) (int64, []byte, bool) {
	var n int64
	i := 0
	for ; i < len(raw) && i < 18 && raw[i] >= '0' && raw[i] <= '9'; i++ {
		n = n*10 + int64(raw[i]-'0')
	}
	if i == 0 || (i < len(raw) && raw[i] >= '0' && raw[i] <= '9') {
		return 0, raw, false
	}
	return n, raw[i:], true
}
