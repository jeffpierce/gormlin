package bridge

import (
	"fmt"
	"testing"
)

// Review of imgnotice round 3 (child result 94b6df72), F5: the per-session
// WARN dedupe must not grow without bound when callers invent digests.
func TestImageWarningDedupeIsBounded(t *testing.T) {
	imageWarningMu.Lock()
	savedSet, savedOrder := imageWarnings, imageWarningOrder
	imageWarnings, imageWarningOrder = map[string]struct{}{}, nil
	imageWarningMu.Unlock()
	t.Cleanup(func() {
		imageWarningMu.Lock()
		imageWarnings, imageWarningOrder = savedSet, savedOrder
		imageWarningMu.Unlock()
	})
	first := imageNotPresented{digest: fmt.Sprintf("%064x", 0), cause: "Image preview unavailable."}
	if !firstImageWarning(first) || firstImageWarning(first) {
		t.Fatal("the same digest and cause must WARN once, then be deduped")
	}
	for i := 1; i <= maxImageWarnings+500; i++ {
		firstImageWarning(imageNotPresented{digest: fmt.Sprintf("%064x", i), cause: "Image preview unavailable."})
	}
	imageWarningMu.Lock()
	size, order := len(imageWarnings), len(imageWarningOrder)
	imageWarningMu.Unlock()
	if size > maxImageWarnings || order > maxImageWarnings {
		t.Fatalf("dedupe grew past its bound: set=%d order=%d bound=%d", size, order, maxImageWarnings)
	}
	if !firstImageWarning(first) {
		t.Fatal("the oldest key should have been forgotten once the bound was passed")
	}
}
