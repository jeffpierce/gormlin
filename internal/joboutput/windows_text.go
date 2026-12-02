package joboutput

import (
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/pipetext"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectWindowsText decodes and masks before slicing a page. As with the raw
// redactor, each stream has bounded surrounding context, may cross pipe reads
// and other streams, but must not join across loss. Text offsets never enter
// the raw capture, durable coverage, or the caller's next cursor.
func projectWindowsText(segments []segmentRow, cut map[seam.JobOutputSource]bool) {
	streams := make(map[seam.JobOutputSource][]int)
	afterGap := false
	flush := func() {
		for source, indexes := range streams {
			var data strings.Builder
			for _, index := range indexes {
				data.Write(segments[index].data)
			}
			fragment := afterGap || cut[source]
			text, widths := pipetext.ProjectUTF16(data.String(), !fragment)
			if widths != nil {
				var safe string
				if fragment {
					safe = diag.RedactFragmentPreservingLength(text)
				} else {
					safe, _ = diag.RedactTextPreservingLength(text)
				}
				rawAt, textAt := 0, 0
				maskedCodePoint := false
				for _, index := range indexes {
					segment := &segments[index]
					nextRaw := rawAt + len(segment.data)
					segment.widths = widths[rawAt:nextRaw]
					start := textAt
					// Keep any previous raw masks, also counting the raw
					// bytes which contributed to a masked UTF-8 code point.
					for i, n := range segment.widths {
						if n > 0 {
							next := textAt + int(n)
							maskedCodePoint = text[textAt:next] != safe[textAt:next]
							textAt = next
						}
						segment.masked[i] = segment.masked[i] || maskedCodePoint
					}
					segment.text = []byte(safe[start:textAt])
					rawAt = nextRaw
				}
			}
			delete(streams, source)
		}
	}
	for index := range segments {
		segment := &segments[index]
		if segment.gapBefore {
			flush()
			afterGap = true
		}
		streams[segment.source] = append(streams[segment.source], index)
	}
	flush()
}

func projectedWidth(widths []uint8) int {
	n := 0
	for _, width := range widths {
		n += int(width)
	}
	return n
}
