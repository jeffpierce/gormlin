package joboutput

import (
	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// redactSegments masks credentials in place. Each stream is joined across
// chunk and page boundaries, and across the lines of the other stream that lie
// between its own, but never across unretained output (gapBefore): a pattern
// check cannot claim anything about bytes that were not retained. Missing
// context is separately exposed on the response.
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
	for index, segment := range segments {
		if segment.gapBefore {
			flush()
		}
		streams[segment.source] = append(streams[segment.source], index)
	}
	flush()
}
