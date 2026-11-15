package joboutput

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectedSegments reads one durable prefix, bounded by the existing capture
// quotas, not the response page. Source context must precede cursor slicing:
// a caller may begin immediately after a credential label or inside a value.
// Logs remain original bytes; only the returned projection is masked.
func (s *Store) projectedSegments(ctx context.Context, target seam.JobTarget, through int64) ([]segmentRow, error) {
	segments := make([]segmentRow, 0)
	var total, previous int64
	rel, err := s.rec.OutputLogPath(target)
	if err != nil {
		return nil, err
	}
	err = s.files.ReadJSONL(rel, func(raw []byte) error {
		if err := ctx.Err(); err != nil {
			return err
		}
		var line logLine
		if err := decodeLine(raw, &line); err != nil {
			return err
		}
		if line.Start >= through {
			return errPageFull
		}
		if line.Start < previous || line.End <= line.Start || int64(len(line.Data)) != line.End-line.Start ||
			(line.Source != seam.JobStdout && line.Source != seam.JobStderr) {
			return outputErr(seam.CodeJobInvalid, "output segment coverage is corrupt")
		}
		end := min(line.End, through)
		data := line.Data[:end-line.Start]
		total += int64(len(data))
		if total > seam.JobOutputPerJobBytes || len(segments) >= seam.JobOutputPerJobChunks {
			return outputErr(seam.CodeJobInvalid, "output log exceeds capture bounds")
		}
		segments = append(segments, segmentRow{start: line.Start, end: end, source: line.Source, data: data})
		previous = end
		return nil
	})
	if err != nil && !errors.Is(err, errPageFull) {
		return nil, fmt.Errorf("joboutput: read %s: %w", rel, err)
	}
	redactSegments(segments)
	return segments, nil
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
		if segment.start > previous {
			flush()
		}
		streams[segment.source] = append(streams[segment.source], index)
		previous = segment.end
	}
	flush()
}
