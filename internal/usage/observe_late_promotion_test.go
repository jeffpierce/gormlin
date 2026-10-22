package usage

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestPromoteLateObservationRequiresNewerCompleteSameTurn(t *testing.T) {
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
	if !promoteLateObservation(view, next) {
		t.Fatal("newer complete event for exact turn was not promoted")
	}
	next.ObservedAt = now.Add(-time.Second)
	if promoteLateObservation(view, next) {
		t.Fatal("older event displaced latest observation")
	}
	next.ObservedAt = now.Add(time.Second)
	next.Counters.InputTokens = &oldTotal
	next.Complete = false
	if promoteLateObservation(view, next) {
		t.Fatal("incomplete event displaced complete observation")
	}
	next.Complete = true
	next.ProviderSession = &seam.ProviderSession{ProviderSessionID: "thread", ProviderTurnID: "other"}
	if promoteLateObservation(view, next) {
		t.Fatal("different turn displaced latest observation")
	}
	next.ProviderSession = session
	decreased := int64(99)
	next.Counters.InputTokens = &decreased
	if promoteLateObservation(view, next) {
		t.Fatal("decreasing thread counters displaced latest observation")
	}
}
