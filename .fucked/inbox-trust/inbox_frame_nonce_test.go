package contextplan

import (
	"regexp"
	"testing"
)

// The project lead, 2026-10-27: web content needs a jittered frame so its end cannot be
// mimicked. Each source region's begin and end carry one fresh value, and
// two regions never share it.
func TestInboxSourceFramesCarryAFreshNonce(t *testing.T) {
	value := regexp.MustCompile(`\[frame=([0-9a-f]{32})\]`)
	first, second := frameNonce(), frameNonce()
	if first == second {
		t.Fatalf("two frames share nonce %s", first)
	}
	begin := value.FindStringSubmatch(sourceBegin(first, "i1", "agent", "").Text)
	end := value.FindStringSubmatch(sourceEnd(first, "i1").Text)
	if begin == nil || end == nil || begin[1] != first || end[1] != first {
		t.Fatalf("begin %v end %v, want frame %s on both", begin, end, first)
	}
}
