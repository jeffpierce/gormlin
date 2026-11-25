package usage

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPromoteLateObservationRequiresCompleteSameTurnNondecreasing(t *testing.T) {
	now := time.Now().UTC()
	oldTotal, newTotal := int64(100), int64(110)
	session := &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "turn"}
	prior := &seam.UsageObservation{Source: "codex.app-server.thread/tokenUsage/updated",
		Scope: "thread_cumulative", Complete: true, ProviderSession: session,
		ObservedAt: now, Counters: seam.UsageCounters{InputTokens: &oldTotal}}
	view := seam.UsageAttemptView{LastObservation: prior}
	next := *prior
	next.ObservedAt = now.Add(time.Second)
	next.Counters.InputTokens = &newTotal
	if ok, _ := promoteLateObservation(view, next); !ok {
		t.Fatal("newer complete event for exact turn was not promoted")
	}
	// The wall clock stepped back between the two snapshots: arrival order and
	// the counters decide, so the later, larger snapshot still replaces it.
	next.ObservedAt = now.Add(-time.Second)
	if ok, cause := promoteLateObservation(view, next); !ok {
		t.Fatalf("later snapshot dropped after a clock step back: %s", cause)
	}
	next.ObservedAt = now.Add(time.Second)
	next.Counters.InputTokens = &oldTotal
	next.Complete = false
	if ok, _ := promoteLateObservation(view, next); ok {
		t.Fatal("incomplete event displaced complete observation")
	}
	next.Complete = true
	next.ProviderSession = &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "other"}
	if ok, _ := promoteLateObservation(view, next); ok {
		t.Fatal("different turn displaced latest observation")
	}
	next.ProviderSession = session
	decreased := int64(99)
	next.Counters.InputTokens = &decreased
	if ok, cause := promoteLateObservation(view, next); ok || cause != "late_snapshot_counters_decreased" {
		t.Fatalf("decreasing thread counters displaced latest observation (cause %q)", cause)
	}
}
