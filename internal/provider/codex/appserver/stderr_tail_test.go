package appserver

import (
	"fmt"
	"strings"
	"testing"
)

func TestStderrTailBoundsAndRedactsCapturedCredentials(t *testing.T) {
	var tail stderrTail
	for i := 0; i < 40; i++ {
		tail.add(fmt.Sprintf("line-%d sk-FAKE_TEST_SECRET eyJFAKE.TEST.SIGNATURE Bearer FAKE_BEARER ", i) + strings.Repeat("x", 2000))
	}
	lines := tail.snapshot()
	if len(lines) != 32 || !strings.HasPrefix(lines[0], "line-8 ") || !strings.HasPrefix(lines[31], "line-39 ") {
		t.Fatal("tail lost its bounded chronological window")
	}
	for _, line := range lines {
		if len(line) > 1024 || strings.Contains(line, "FAKE_TEST_SECRET") || strings.Contains(line, "eyJFAKE") || strings.Contains(line, "FAKE_BEARER") {
			t.Fatal("tail leaked a credential fixture or exceeded the byte bound")
		}
	}
}

func TestStderrDrainContinuesAfterOversizedLine(t *testing.T) {
	var input strings.Builder
	input.WriteString(strings.Repeat("x", 2<<20))
	input.WriteByte('\n')
	for i := 0; i < 40; i++ {
		fmt.Fprintf(&input, "after-overflow-%d\n", i)
	}
	c := &Conn{}
	c.drainStderr(strings.NewReader(input.String()))
	lines := c.stderrTail.snapshot()
	if len(lines) != 32 || lines[len(lines)-1] != "after-overflow-39" {
		t.Fatal("oversized stderr stopped pipe draining or discarded later causes")
	}
}
