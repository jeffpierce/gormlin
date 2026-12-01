package message

import (
	"context"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The late effort resolution publishes op.routeModel and op.requestSettings
// while the context meter reads them under a.mu (acceptedContextBudget). Run
// with -race: on effortrace 9f9794cf9 the unlocked writes raced the reader
// (Sonnet review, Mon 2026-11-30 ~21:08 PT: write dispatch_effort_observation.go:25
// vs read context_budget.go:202).
func TestLateEffortResolutionPublishesUnderAuthorityLock(t *testing.T) {
	latestFacts := &seam.ModelCapabilities{Effort: &seam.ModelEffortCapability{Levels: map[string]seam.ModelCapabilitySupport{
		"low": {}, "medium": {}, "high": {}, "xhigh": {}, "max": {},
	}}}
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	for i := 0; i < 50; i++ {
		job := effortObservationJob()
		job.op.conversationID = "race-conversation"
		latest := seam.CloneRouteModelCoordinate(job.routeModel)
		latest.ObservationID, latest.Capabilities = "inventory-late", latestFacts
		a := &Authority{inFlight: map[seam.OpaqueID]*opState{"op": job.op},
			readRouteModelChoice: func(context.Context, seam.ConfigRevision, seam.RouteModelIntent) (seam.RouteModelCoordinate, seam.UsageBindingMetadata, *seam.TypedError) {
				return *latest, seam.UsageBindingMetadata{}, nil
			}}
		intent := job.routeModel.RouteModelIntent
		target := seam.ContextWindowTarget{ConversationID: "race-conversation", RouteModel: &intent}
		var wg sync.WaitGroup
		wg.Add(1)
		go func() {
			defer wg.Done()
			for j := 0; j < 20; j++ {
				_, _, _ = a.acceptedContextBudget(target)
			}
		}()
		a.resolveEffortFromLateObservation(context.Background(), job, logger)
		wg.Wait()
		a.mu.Lock()
		effort := job.op.requestSettings.Effort
		a.mu.Unlock()
		if effort != "xhigh" {
			t.Fatalf("published effort %q, want xhigh", effort)
		}
	}
}
