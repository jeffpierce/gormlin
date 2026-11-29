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
//
// cut names the streams whose first segment here is not the first byte that
// stream wrote: earlier output was left out of the window or was not retained.
// Such a stream, and every stream after unretained output, may start inside a
// quoted string, so it is masked as a fragment (diag.RedactFragmentPreservingLength):
// under each way its first quote can be read. A stream read from its first
// byte is masked exactly as the whole stream is.
func redactSegments(segments []segmentRow, cut map[seam.JobOutputSource]bool) {
	streams := make(map[seam.JobOutputSource][]int)
	afterGap := false
	flush := func() {
		for source, indexes := range streams {
			var data []byte
			for _, index := range indexes {
				data = append(data, segments[index].data...)
			}
			var safe string
			if afterGap || cut[source] {
				safe = diag.RedactFragmentPreservingLength(string(data))
			} else {
				safe, _ = diag.RedactTextPreservingLength(string(data))
			}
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
			afterGap = true
		}
		streams[segment.source] = append(streams[segment.source], index)
	}
	flush()
}
