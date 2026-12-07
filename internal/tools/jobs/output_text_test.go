package jobs

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func rawPart(start int64, source seam.JobOutputSource, data string) seam.JobOutputPart {
	return seam.JobOutputPart{Start: start, End: start + int64(len(data)), Source: source, Data: []byte(data)}
}

func TestAlignPageEndsOnTheLastLineEndAndMovesTheRestToTheNextPage(t *testing.T) {
	page := seam.JobOutputPage{HasMore: true, NextCursor: 31, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "one\ntwo\nthr"), rawPart(11, seam.JobStderr, "warn: hal"), rawPart(20, seam.JobStdout, "ee\nfour par"),
	}}
	got := alignPageToLine(&page)
	if got.Decision != "line" || got.TrimmedBytes != 8 || page.NextCursor != 23 || len(page.Parts) != 3 || string(page.Parts[2].Data) != "ee\n" || page.Parts[2].End != 23 {
		t.Fatalf("alignment = %+v, next=%d parts=%+v", got, page.NextCursor, page.Parts)
	}
	page = seam.JobOutputPage{HasMore: true, NextCursor: 15, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "a\nb\n"), {Start: 4, End: 10, Gap: true, GapReason: "job_quota"}, rawPart(10, seam.JobStdout, "after"),
	}}
	if got = alignPageToLine(&page); got.Decision != "gap" || page.NextCursor != 10 || len(page.Parts) != 2 || got.TrimmedBytes != 5 {
		t.Fatalf("gap alignment = %+v next=%d parts=%d", got, page.NextCursor, len(page.Parts))
	}
	// One line longer than the page ends on a character boundary: "é" is not split.
	page = seam.JobOutputPage{HasMore: true, NextCursor: 6, Parts: []seam.JobOutputPart{{Start: 0, End: 6, Source: seam.JobStdout, Data: []byte("abcdé"[:5])}}}
	page.Parts[0].End = 5
	page.NextCursor = 5
	if got = alignPageToLine(&page); got.Decision != "rune" || page.NextCursor != 4 || string(page.Parts[0].Data) != "abcd" {
		t.Fatalf("rune alignment = %+v next=%d data=%q", got, page.NextCursor, page.Parts[0].Data)
	}
	last := seam.JobOutputPage{HasMore: false, NextCursor: 7, Parts: []seam.JobOutputPart{rawPart(0, seam.JobStdout, "no newl")}}
	if got = alignPageToLine(&last); got.Decision != "unchanged" || last.NextCursor != 7 {
		t.Fatalf("last page was changed: %+v", got)
	}
}

func TestOutputPartIsTextUnlessItIsNotUTF8(t *testing.T) {
	page := seam.JobOutputPage{NextCursor: 13, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "naïve text\n"), rawPart(12, seam.JobStdout, "\xff"),
	}}
	reply, _ := redactOutputPage(page)
	if reply.Parts[0].TextUTF8 == nil || *reply.Parts[0].TextUTF8 != "naïve text\n" || reply.Parts[0].Data != nil {
		t.Fatalf("UTF-8 part = %+v", reply.Parts[0])
	}
	if reply.Parts[1].TextUTF8 != nil || string(reply.Parts[1].Data) != "\xff" || reply.TextParts != 1 || reply.BinaryParts != 1 {
		t.Fatalf("binary part = %+v (text %d, binary %d)", reply.Parts[1], reply.TextParts, reply.BinaryParts)
	}
}

// Reported by Dot on PR #49 at 07704d1. A page that ends on stderr's line end
// can leave stdout's last bytes as half a character; the page ends before
// that character instead, and the next page reads it whole.
func TestPageDoesNotEndAStreamInsideACharacter(t *testing.T) {
	page := seam.JobOutputPage{HasMore: true, NextCursor: 6, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "ab\xc3"), rawPart(3, seam.JobStderr, "xy\n"),
	}}
	got := alignPageToLine(&page)
	if got.Decision != "character" || page.NextCursor != 2 || len(page.Parts) != 1 || string(page.Parts[0].Data) != "ab" || got.TrimmedBytes != 4 {
		t.Fatalf("alignment %+v, next %d, parts %+v", got, page.NextCursor, page.Parts)
	}
	reply, _ := redactOutputPage(seam.JobOutputPage{NextCursor: 8, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "ab\xc3"), rawPart(3, seam.JobStderr, "xy\n"), rawPart(6, seam.JobStdout, "\xa9\n"),
	}})
	first, last := reply.Parts[0], reply.Parts[2]
	if first.TextUTF8 == nil || *first.TextUTF8 != "abé" || first.TextIncludesNextPartBytes != 1 ||
		last.TextUTF8 == nil || *last.TextUTF8 != "\n" || last.TextStartsInPreviousPartBytes != 1 || first.Start != 0 || last.Start != 6 {
		t.Fatalf("split character text: first %+v last %+v", first, last)
	}
}
