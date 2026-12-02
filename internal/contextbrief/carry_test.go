package contextbrief

import (
	"fmt"
	"strings"
	"testing"
)

func TestCarrySectionsAndItems(t *testing.T) {
	cases := []struct {
		name, previous, next string
		dropped              bool
	}{
		{"same heading", "REQUESTS:\n- \"fix this\" (12:30)", "REQUESTS:\n- \"fix this\" (12:30)", false},
		{"moved", "RULINGS:\n- \"keep this\" (12:30)", "FACTS:\n- \"keep this\" (12:30)", true},
		{"lost time", "RULINGS:\n- \"keep this\" (time unknown)", "RULINGS:\n- \"keep this\"", true},
		{"short quote", "REQUESTS:\n- \"go\" (12:30)", "REQUESTS:\n- \"no\" (12:30)", true},
		{"multiline quote", "RULINGS:\n- \"first line\nsecond line\" (12:30)", "RULINGS:\n- \"first line second line\" (12:30)", false},
		{"undelimited quote", "REQUESTS:\n- fix the thing (12:30)", "REQUESTS:\n- fix the thing (12:30)", false},
		{"numbered continuation", "REQUESTS:\n- \"first line\n2. second line\n- third line\" (12:30)", "REQUESTS:\n- \"first line\n2. second line\n- third line\" (12:30)", false},
		{"bulleted continuation reflowed", "RULINGS:\n- \"first line\n- second line\" (12:30)", "RULINGS:\n- \"first line - second line\" (12:30)", false},
		{"substring of a word", "REQUESTS:\n- \"go\" (12:30)", "REQUESTS:\n- \"forgo\" (12:30)", true},
		{"word inside longer text", "REQUESTS:\n- \"go\" (12:30)", "REQUESTS:\n- \"go now\" (12:30)", false}, {"done", "REQUESTS:\n- \"fix it\" (12:30)", "REQUESTS:\n- \"fix it\": done", false},
		{"obsolete", "RULINGS:\n- \"old rule\" (12:30)", "RULINGS:\n- \"old rule\": obsolete", false},
		{"prefix", "RULINGS:\n- \"this is a long ruling with more than forty characters remaining\" (12:30)", "RULINGS:\n- \"this is a long ruling with more than forty characters\" (12:30)", true},
		{"id kept", "IN FLIGHT:\n- job run-123456 running", "IN FLIGHT:\n- job run-123456 running", false},
		{"id moved", "IN FLIGHT:\n- job run-123456 running", "FACTS:\n- job run-123456 running", true},
		{"id done", "IN FLIGHT:\n- job run-123456 running", "FACTS:\n- job run-123456 done", false},
		{"id substring", "IN FLIGHT:\n- job run-123456 running", "IN FLIGHT:\n- job run-1234567 running", true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := CheckCarry(tc.previous, tc.next)
			if got.Checked != 1 || (len(got.Dropped) != 0) != tc.dropped {
				t.Fatalf("got %+v, want one checked and dropped=%v", got, tc.dropped)
			}
		})
	}
}

// A stray quote mark must not swallow the rest of the section: its continuation
// stops at a blank line or a heading, and after maxQuoteContinuation list lines.
func TestCarryItemsStrayQuoteIsBounded(t *testing.T) {
	var long strings.Builder
	long.WriteString("- 5\" pipe (12:30)")
	for i := 0; i < maxQuoteContinuation+2; i++ {
		fmt.Fprintf(&long, "\n- item %d", i)
	}
	for _, tc := range []struct {
		name, section string
		want          int
	}{
		{"blank line", "- 5\" pipe (12:30)\n\n- \"keep b\" (12:31)\n- \"keep c\" (12:32)", 3},
		{"markdown heading", "- 5\" pipe (12:30)\n### Later\n- \"keep b\" (12:31)", 2},
		{"brief heading", "- 5\" pipe (12:30)\nRULINGS:\n- \"keep b\" (12:31)", 2},
		{"cap", long.String(), 3},
	} {
		if got := carryItems(tc.section); len(got) != tc.want {
			t.Fatalf("%s: %d items %q, want %d", tc.name, len(got), got, tc.want)
		}
	}
	// Through CheckCarry: the item after the blank line is checked on its own.
	got := CheckCarry("REQUESTS:\n- 5\" pipe (12:30)\n\n- \"keep b\" (12:31)", "REQUESTS:\n- 5\" pipe (12:30)")
	if got.Checked != 2 || len(got.Dropped) != 1 || !strings.Contains(got.Dropped[0], "keep b") {
		t.Fatalf("got %+v, want 2 checked and keep b dropped", got)
	}
}

func TestCarryItemsQuoteContinuation(t *testing.T) {
	section := "- \"a\n2. b\n- c\" (12:30)\n- \"d\" (12:31)\n3) plain\n- “e\n- f” x\n- g"
	got := carryItems(section)
	want := []string{"\"a\n2. b\n- c\" (12:30)", "\"d\" (12:31)", "plain", "“e\n- f” x", "g"}
	if len(got) != len(want) {
		t.Fatalf("got %q, want %q", got, want)
	}
	for i := range want {
		if got[i] != want[i] {
			t.Fatalf("item %d: got %q, want %q", i, got[i], want[i])
		}
	}
}
