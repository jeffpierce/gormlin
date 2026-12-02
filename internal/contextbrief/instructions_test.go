package contextbrief

import (
	"strings"
	"testing"
)

func TestSummaryInstructionsHeadingsAndDelegator(t *testing.T) {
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
			if !strings.Contains(instruction, "delegator") {
				t.Fatal("missing delegator attribution")
			}
		})
	}
	if !strings.Contains(HandoffInstruction, "delegator") {
		t.Fatal("handoff missing delegator attribution")
	}
	if n := len(CompactSummaryInstruction); n > 1536 {
		t.Fatalf("compact instruction is %d bytes, limit 1536", n)
	}
}
