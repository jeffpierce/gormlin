package palace

import (
	"context"
	"errors"
	"testing"
)

// scanBreaksView yields one agent_def and then fails, as a released view or a cancelled context does mid-scan.
type scanBreaksView struct {
	archivedCoverageView
	cause error
}

func (v *scanBreaksView) EachMemory(_ context.Context, fn func(Memory) bool) error {
	fn(Memory{ID: 7, MemoryType: "agent_def", Subject: "agent:prime:main"})
	return v.cause
}

// A scan that ends early must be an error, never a short list: a short list reads as "this agent has no
// definition" (prime would look unconfigured at boot) or "no other agent shares these entries" (a retire would
// break that agent).
func TestAgentDefScanThatEndsEarlyIsAnError(t *testing.T) {
	cause := errors.New("view released mid-scan")
	defs, err := agentDefsFor(context.Background(), &scanBreaksView{cause: cause}, "agent:prime:main")
	if !errors.Is(err, cause) {
		t.Fatalf("agentDefsFor = %d defs, err %v; want the scan error", len(defs), err)
	}
}
