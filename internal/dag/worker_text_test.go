package dag

import (
	"fmt"
	"strings"
	"testing"
	"unicode/utf8"
)

func TestDAGWorkerTextTruncatesAtUTF8Boundary(t *testing.T) {
	for _, input := range []string{
		strings.Repeat("x", maxReportText+1),
		strings.Repeat("界", maxReportText/3+20),
	} {
		got := truncateDAGWorkerText(input)
		if len(got) > maxReportText || !utf8.ValidString(got) {
			t.Fatalf("truncated text length=%d valid=%v", len(got), utf8.ValidString(got))
		}
		markerStart := strings.LastIndex(got, "[cut at ")
		var prefixBytes, originalBytes int
		if markerStart < 0 {
			t.Fatalf("truncated text has no visible size marker: %q", got)
		}
		if parsed, err := fmt.Sscanf(got[markerStart:], "[cut at %d of %d bytes]", &prefixBytes, &originalBytes); err != nil || parsed != 2 {
			t.Fatalf("truncated text marker is malformed: %q (%d, %v)", got[markerStart:], parsed, err)
		}
		if originalBytes != len(input) || prefixBytes >= originalBytes || !utf8.ValidString(input[:prefixBytes]) || got != input[:prefixBytes]+" "+got[markerStart:] {
			t.Fatalf("size marker disagrees with truncated result: prefix=%d original=%d result=%q", prefixBytes, originalBytes, got)
		}
		if got == input {
			t.Fatal("oversized worker text was unchanged")
		}
	}
	const within = "accepted as-is"
	if got := truncateDAGWorkerText(within); got != within {
		t.Fatalf("short text changed: %q", got)
	}
}

func TestDAGTitleTruncatesAtRuneLimit(t *testing.T) {
	input := strings.Repeat("界", 201)
	got := truncateDAGTitle(input, 200)
	if utf8.RuneCountInString(got) != 200 || !strings.HasSuffix(got, "…") {
		t.Fatalf("truncated title has %d runes and suffix %q", utf8.RuneCountInString(got), got[len(got)-3:])
	}
}
