package contextbrief

import (
	"strings"
	"testing"
)

func TestSummaryInstructionsHeadings(t *testing.T) {
	for name, instruction := range map[string]string{"summary": SummaryInstruction, "compact": CompactSummaryInstruction} {
		t.Run(name, func(t *testing.T) {
			pos := 0
			for _, heading := range Headings {
				needle := "\n" + heading + ":"
				i := strings.Index(instruction[pos:], needle)
				if i < 0 {
					t.Fatalf("missing or out-of-order heading %q", heading)
				}
				pos += i + len(needle)
			}
			if strings.Contains(strings.ToLower(instruction), "delegator") {
				t.Fatal("instruction names a delegator author that no longer exists")
			}
		})
	}
	if strings.Contains(strings.ToLower(HandoffInstruction), "delegator") {
		t.Fatal("handoff names a delegator author that no longer exists")
	}
	if n := len(CompactSummaryInstruction); n > 1536 {
		t.Fatalf("compact instruction is %d bytes, limit 1536", n)
	}
}
