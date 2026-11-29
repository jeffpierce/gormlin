package exec

import (
	"strings"
	"testing"
)

// One line longer than the inline limit has no later lines to show, so its own
// end is the tail. Most commands end their output with a line end; that must
// not hide it (noted by the review of 1777380b2: with only a terminal newline
// added, the long line's end was left out).
func TestTruncateOutputShowsTheEndOfOneLongLine(t *testing.T) {
	long := "HEADMARK" + strings.Repeat("a", 2*maxOutputBytes) + "TAILMARK"
	for name, text := range map[string]string{"no line end": long, "line end": long + "\n", "windows line end": long + "\r\n"} {
		got := truncateOutput(text)
		if !strings.HasPrefix(got, "HEADMARK") || !strings.Contains(got, "OUTPUT_TRUNCATED") {
			t.Fatalf("%s: no head or no marker in %d bytes", name, len(got))
		}
		if !strings.HasSuffix(strings.TrimRight(got, "\r\n"), "TAILMARK") {
			t.Fatalf("%s: the end of the line is not shown; result ends %q", name, got[max(0, len(got)-40):])
		}
		if len(got) > maxOutputBytes {
			t.Fatalf("%s: preview is %d bytes, over the %d inline limit", name, len(got), maxOutputBytes)
		}
	}
}

// A long line followed by short ones: the tail is the last line, as before,
// and the final line end is not counted as a line of its own.
func TestTruncateOutputTailIsTheLastLine(t *testing.T) {
	text := strings.Repeat("a", 2*maxOutputBytes) + "\nsecond\nlast\n"
	got := truncateOutput(text)
	if !strings.HasSuffix(got, "\nlast\n") {
		t.Fatalf("tail is not the last lines; result ends %q", got[max(0, len(got)-40):])
	}
	if !strings.Contains(got, "(3 lines, ") {
		t.Fatalf("the marker does not count three lines: %q", got[strings.Index(got, "--- OUTPUT"):][:120])
	}
}
