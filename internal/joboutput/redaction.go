package joboutput

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// redactionContextBytes is how much output on each side of a page is read with
// it, so a credential that starts before the page or ends after it is still
// recognised whole. It is far longer than any pattern the redactor knows (a
// PEM key block is a few KiB). A page never loads more than this around
// itself, whatever the job retained.
const redactionContextBytes = 256 << 10

// projection is the part of one job's log a page needs.
type projection struct {
	segments []segmentRow // lines overlapping the window, masked, in order
	gapSeen  bool         // output missing between two lines read, before or inside the window
	lastEnd  int64        // where the last line read ends; 0 when none was read
	next     int64        // start of the first line at or past the window; -1 when the log ends first
}

// projectedSegments reads the lines of target's log that overlap [from,
// through), clipped at durable. Lines wholly before the window are passed by
// their offsets alone, without decoding their data, so the cost of a page is
// one sequential pass to its position and the memory is the window. Source
// context must precede cursor slicing: a caller may begin immediately after a
// credential label or inside a value, which is why the window is wider than the
// page. Logs remain original bytes; only the returned projection is masked.
func (s *Store) projectedSegments(ctx context.Context, target seam.JobTarget, from, through, durable int64) (projection, error) {
	out := projection{segments: make([]segmentRow, 0), next: -1}
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return out, err
	}
	err = s.files.ReadJSONL(rel, func(raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		start, end, ok := lineSpan(raw)
		var line logLine
		decoded := false
		if !ok {
			if err := decodeLine(raw, &line); err != nil {
				return err
			}
			start, end, decoded = line.Start, line.End, true
		}
		if start < out.lastEnd || end <= start {
			return outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		if start >= durable {
			return errPageFull
		}
		if start != out.lastEnd {
			out.gapSeen = true
		}
		if start >= through {
			out.next = start
			return errPageFull
		}
		out.lastEnd = end
		if end <= from {
			return nil
		}
		if !decoded {
			if err := decodeLine(raw, &line); err != nil {
				return err
			}
		}
		if line.Start != start || line.End != end || int64(len(line.Data)) != end-start ||
			(line.Source != seam.JobStdout && line.Source != seam.JobStderr) {
			return outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		clipped := min(end, durable)
		out.segments = append(out.segments, segmentRow{start: start, end: clipped, source: line.Source, data: line.Data[:clipped-start]})
		return nil
	})
	if err != nil && !errors.Is(err, errPageFull) {
		return out, fmt.Errorf("joboutput: read %s: %w", rel, err)
	}
	redactSegments(out.segments)
	return out, nil
}

// lineSpan reads the offsets of a log line from its head, {"start":N,"end":M,
// which is how a logLine is written. ok is false for anything else, and the
// caller decodes the whole line instead.
func lineSpan(raw []byte) (start, end int64, ok bool) {
	rest, ok := cutPrefix(raw, `{"start":`)
	if !ok {
		return 0, 0, false
	}
	if start, rest, ok = leadingInt(rest); !ok {
		return 0, 0, false
	}
	if rest, ok = cutPrefix(rest, `,"end":`); !ok {
		return 0, 0, false
	}
	if end, rest, ok = leadingInt(rest); !ok || len(rest) == 0 || rest[0] != ',' {
		return 0, 0, false
	}
	return start, end, true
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

// Streams are joined across chunk and page boundaries, but never across an
// unretained gap. Missing context is separately exposed on the response; a
// pattern check cannot claim anything about bytes that were not retained.
func redactSegments(segments []segmentRow) {
	streams := make(map[seam.JobOutputSource][]int)
	flush := func() {
		for source, indexes := range streams {
			var data []byte
			for _, index := range indexes {
				data = append(data, segments[index].data...)
			}
			safe, _ := diag.RedactTextPreservingLength(string(data))
			offset := 0
			for _, index := range indexes {
				segment := &segments[index]
				segment.masked = make([]bool, len(segment.data))
				for i := range segment.data {
					segment.masked[i] = segment.data[i] != safe[offset+i]
					segment.data[i] = safe[offset+i]
				}
				offset += len(segment.data)
			}
			delete(streams, source)
		}
	}
	var previous int64
	for index, segment := range segments {
		if index > 0 && segment.start > previous {
			flush()
		}
		streams[segment.source] = append(streams[segment.source], index)
		previous = segment.end
	}
	flush()
}
