package jobs

import (
	"fmt"
	"strings"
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

func describeParts(reply outputReply) string {
	var got []string
	for _, part := range reply.Parts {
		switch {
		case part.UTF8Fragment != "":
			got = append(got, fmt.Sprintf("%d-%d fragment %s", part.Start, part.End, part.UTF8Fragment))
		case part.TextUTF8 != nil:
			got = append(got, fmt.Sprintf("%d-%d text %q", part.Start, part.End, *part.TextUTF8))
		case part.Gap:
			got = append(got, fmt.Sprintf("%d-%d gap", part.Start, part.End))
		default:
			got = append(got, fmt.Sprintf("%d-%d binary", part.Start, part.End))
		}
	}
	return strings.Join(got, "; ")
}

// When the rest of a character is not on the page, its bytes are a UTF-8
// fragment only as far as the stream's own bytes show. With the bytes before
// the page unseen and a gap after, both edges are only possibly inside a
// character; the text around them is still text.
func TestCharacterPiecesWithoutTheirRestAreFragmentsNotBinary(t *testing.T) {
	reply, _ := redactOutputPage(seam.JobOutputPage{RequestedCursor: 1, NextCursor: 12, Parts: []seam.JobOutputPart{
		rawPart(1, seam.JobStdout, "\xa9 caf\xc3"), {Start: 7, End: 10, Gap: true}, rawPart(10, seam.JobStdout, "ok"),
	}})
	want := "1-2 fragment possibly_starts_inside_a_character; " + `2-6 text " caf"; ` +
		"6-7 fragment possibly_ends_inside_a_character; 7-10 gap; " + `10-12 text "ok"`
	if got := describeParts(reply); got != want || reply.BinaryParts != 0 || reply.FragmentParts != 2 {
		t.Fatalf("parts:\n got %v\nwant %v (binary %d, fragments %d)", got, want, reply.BinaryParts, reply.FragmentParts)
	}
}

// A leading continuation byte is confirmed inside a character only when its
// own stream's bytes before the page start that character; preceding bytes
// that start none make it binary; an unfinished character at the end of
// complete output is binary, since its rest never comes.
func TestLeadingAndTrailingFragmentsFollowTheStreamsOwnBytes(t *testing.T) {
	coverage := seam.JobOutputCoverage{Closed: true, DrainComplete: true}
	for _, tc := range []struct {
		name   string
		before map[seam.JobOutputSource][]byte
		parts  []seam.JobOutputPart
		want   string
	}{
		{"confirmed by the stream's own preceding byte",
			map[seam.JobOutputSource][]byte{seam.JobStdout: []byte("\xc3"), seam.JobStderr: nil},
			[]seam.JobOutputPart{rawPart(5, seam.JobStdout, "\xa9ok")},
			"5-6 fragment starts_inside_a_character; " + `6-8 text "ok"`},
		{"preceding bytes start no character",
			map[seam.JobOutputSource][]byte{seam.JobStdout: []byte("a")},
			[]seam.JobOutputPart{rawPart(5, seam.JobStdout, "\xa9ok")},
			"5-6 binary; " + `6-8 text "ok"`},
		{"only the continuation bytes the character needs",
			map[seam.JobOutputSource][]byte{seam.JobStdout: []byte("\xc3")},
			[]seam.JobOutputPart{rawPart(5, seam.JobStdout, "\xa9\xa9ok")},
			"5-6 fragment starts_inside_a_character; 6-7 binary; " + `7-9 text "ok"`},
		{"the other stream's bytes between are not the fragment's",
			map[seam.JobOutputSource][]byte{seam.JobStdout: []byte("\xf0")},
			[]seam.JobOutputPart{rawPart(5, seam.JobStdout, "\x9f"), rawPart(6, seam.JobStderr, "x"), rawPart(7, seam.JobStdout, "\x98\x80!")},
			"5-6 fragment starts_inside_a_character; " + `6-7 text "x"; ` + "7-9 fragment starts_inside_a_character; " + `9-10 text "!"`},
		{"unfinished at the end of complete output",
			nil,
			[]seam.JobOutputPart{rawPart(0, seam.JobStdout, "ok\xc3")},
			`0-2 text "ok"; 2-3 binary`},
	} {
		page := seam.JobOutputPage{Coverage: coverage, Parts: tc.parts}
		page.RequestedCursor, page.NextCursor = tc.parts[0].Start, tc.parts[len(tc.parts)-1].End
		reply, _ := redactOutputPageEndingAt(page, nil, tc.before)
		if got := describeParts(reply); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}

// precedingBytes keeps a stream's own last bytes before the page, back to
// the start of its last character, and leaves a stream out when a gap lies
// between, or when the read does not reach its bytes or offset 0.
func TestPrecedingBytesAreTheStreamsOwnAndKnownOnlyWhenSeen(t *testing.T) {
	sources := []seam.JobOutputSource{seam.JobStdout, seam.JobStderr}
	behind := seam.JobOutputPage{NextCursor: 10, Parts: []seam.JobOutputPart{
		rawPart(4, seam.JobStdout, "a\xf0\x9f"), rawPart(7, seam.JobStderr, "xyz"),
	}}
	got := precedingBytes(behind, 4, 10, sources)
	if string(got[seam.JobStdout]) != "\xf0\x9f" {
		t.Fatalf("stdout tail %q", got[seam.JobStdout])
	}
	if tail, ok := got[seam.JobStderr]; !ok || string(tail) != "z" {
		t.Fatalf("stderr tail %q %v", tail, ok)
	}
	got = precedingBytes(seam.JobOutputPage{NextCursor: 10, Parts: []seam.JobOutputPart{rawPart(4, seam.JobStderr, "xyzxyz")}}, 4, 10, sources)
	if _, ok := got[seam.JobStdout]; ok {
		t.Fatal("stdout bytes before the read were treated as known")
	}
	got = precedingBytes(seam.JobOutputPage{NextCursor: 10, Parts: []seam.JobOutputPart{rawPart(0, seam.JobStderr, "xyzxyzxyzx")}}, 0, 10, sources)
	if tail, ok := got[seam.JobStdout]; !ok || tail != nil {
		t.Fatalf("stdout with no bytes since offset 0: %q %v", tail, ok)
	}
	got = precedingBytes(seam.JobOutputPage{NextCursor: 10, Parts: []seam.JobOutputPart{
		rawPart(0, seam.JobStdout, "\xc3"), {Start: 1, End: 10, Gap: true}}}, 0, 10, sources)
	if len(got) != 0 {
		t.Fatalf("bytes before a gap were treated as known: %q", got)
	}
}

// A continuation that leaves its character unfinished is confirmed only
// while the rest may still come: not when the stream's next byte starts
// another character, and not when the output is complete without it.
func TestAnUnfinishedLeadingCharacterIsConfirmedOnlyWhileItsRestMayCome(t *testing.T) {
	before := map[seam.JobOutputSource][]byte{seam.JobStdout: []byte("\xf0")}
	for _, tc := range []struct {
		name     string
		coverage seam.JobOutputCoverage
		data     string
		want     string
	}{
		{"still running", seam.JobOutputCoverage{}, "\x9f", "5-6 fragment starts_inside_a_character"},
		{"complete", seam.JobOutputCoverage{Closed: true, DrainComplete: true}, "\x9f", "5-6 binary"},
		{"next byte starts another character", seam.JobOutputCoverage{}, "\x9fA", `5-6 binary; 6-7 text "A"`},
	} {
		page := seam.JobOutputPage{Coverage: tc.coverage, RequestedCursor: 5, NextCursor: 5 + int64(len(tc.data)),
			Parts: []seam.JobOutputPart{rawPart(5, seam.JobStdout, tc.data)}}
		reply, _ := redactOutputPageEndingAt(page, nil, before)
		if got := describeParts(reply); got != tc.want {
			t.Errorf("%s:\n got %s\nwant %s", tc.name, got, tc.want)
		}
	}
}
