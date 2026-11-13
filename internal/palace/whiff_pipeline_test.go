package palace

// whiff_pipeline_test.go — Gormlin-native. This is the test whiff_pipeline.go's header
// names in place of the earlier implementation's pipeline test, which is NOT CARRIED
// and NOT DELETED: every one of its fixtures builds a live *Engine (NewNamed,
// e.Set, e.SetEmbedder) and drives the package-level RecallMany, neither of which
// exists against the projection seam, so it cannot compile here. Recorded as
// "not carried, covered by TestWhiffPipeline* below".
//
// What is only observable at the composition level, and is asserted here:
//  1. the ORDER — eligibility declines the whole turn before any embed or
//     retrieval cost, and nothing downstream runs;
//  2. that a silence is always readable back to the gate that produced it;
//  3. that the pipeline acquires and RELEASES its View, so nothing is held past a
//     Generation (the seam's second rule) — asserted by mutating the store after
//     a run and reading the new Generation on the next one;
//  4. that the tool face's entry point (Whiff) never fails a turn.
//
// The store, the recall service and every stage are real. Only the embedder is
// absent, which is the contract's own degraded path.

import (
	"context"
	"fmt"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func whiffPipelineFixture(t *testing.T) (*WhiffPipeline, *Store, context.Context) {
	t.Helper()
	store, ctx := recallTestStore(t)
	pipeline := NewWhiffPipeline(WhiffPipelineConfig{
		Recall:    recallTestService(store),
		Source:    store,
		Databases: []string{"main"},
		Log:       slog.Default(),
	})
	return pipeline, store, ctx
}

func whiffPipelineStages(observation WhiffObservation) []string {
	stages := make([]string, 0, len(observation.Decisions))
	for _, decision := range observation.Decisions {
		stages = append(stages, decision.Stage)
	}
	return stages
}

func whiffPipelineHasStage(observation WhiffObservation, stage string) bool {
	for _, decision := range observation.Decisions {
		if decision.Stage == stage {
			return true
		}
	}
	return false
}

// TestWhiffPipelineIneligiblePromptStopsBeforeAnyCost is step 1's position in the
// order: a greeting declines the whole turn, and no segmentation, retrieval or
// candidate gate runs after it. The earlier implementation asserted the same rule through an
// Engine; the observable is the decision stream, not the engine.
func TestWhiffPipelineIneligiblePromptStopsBeforeAnyCost(t *testing.T) {
	pipeline, _, ctx := whiffPipelineFixture(t)

	observation := pipeline.Run(ctx, "hi", "")

	if len(observation.Decisions) != 1 {
		t.Fatalf("decisions = %v, want exactly the eligibility ruling", whiffPipelineStages(observation))
	}
	decision := observation.Decisions[0]
	if decision.Admit || decision.Reason != WhiffReasonPromptIneligible {
		t.Fatalf("eligibility decision = %#v, want suppressed as %q", decision, WhiffReasonPromptIneligible)
	}
	if observation.PromptSegments != 0 || observation.Considered != 0 {
		t.Fatalf("segments = %d, considered = %d, want no cost paid after an ineligible prompt",
			observation.PromptSegments, observation.Considered)
	}
	if len(observation.Payload.Hits) != 0 || observation.Payload.GraphWalkInvite {
		t.Fatalf("payload = %#v, want silence with no walk invitation", observation.Payload)
	}
}

// TestWhiffPipelineSilenceIsAlwaysExplicable is the family's governing rule:
// returning nothing is correct and frequent, and never bare. An eligible prompt
// with no embedder degrades prose to anchors, so the run must still record which
// stage produced the silence rather than answering with an empty payload and no
// receipt.
func TestWhiffPipelineSilenceIsAlwaysExplicable(t *testing.T) {
	pipeline, _, ctx := whiffPipelineFixture(t)

	observation := pipeline.Run(ctx, "what did we decide about the rendering pipeline roadmap?", "")

	if len(observation.Payload.Hits) != 0 {
		t.Fatalf("hits = %#v, want silence: no embedder means no cosine to clear the admission floor",
			observation.Payload.Hits)
	}
	if len(observation.Decisions) == 0 {
		t.Fatal("decisions = none, want at least the stage that produced the silence")
	}
	if !observation.Degraded {
		t.Fatal("Degraded = false, want the run marked degraded: prose segmentation had no embedder")
	}
	if !whiffPipelineHasStage(observation, whiffSegmentationStageName) {
		t.Fatalf("stages = %v, want the %q receipt explaining the missing prose",
			whiffPipelineStages(observation), whiffSegmentationStageName)
	}
	for _, decision := range observation.Decisions {
		if decision.Stage == "" {
			t.Fatalf("decision %#v carries no stage; a silence must name the gate that produced it", decision)
		}
	}
}

// TestWhiffPipelineReleasesItsViewEachRun is the seam's second rule at
// composition level: a projection never holds borrowed bytes past a Generation.
// If Run leaked its View, the Store could not publish a new Generation past it
// and the second run would read the old one. The observable is that a record
// saved between two runs is visible to the second run's own View.
func TestWhiffPipelineReleasesItsViewEachRun(t *testing.T) {
	pipeline, store, ctx := whiffPipelineFixture(t)

	const prompt = "what did we decide about the rendering pipeline roadmap?"
	before, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	pipeline.Run(ctx, prompt, "")

	mutation := seam.PalaceMemoryMutation{CommandID: "whiff-pipeline-release", Database: "main", Action: "save",
		Memory: seam.PalaceMemory{MemoryType: "note", Subject: "rendering pipeline addendum",
			Content: "an addendum saved between two whiff runs"}}
	if _, err := store.MutateMemory(ctx, mutation); err != nil {
		t.Fatal(err)
	}
	after, err := store.CurrentGeneration(ctx, "main")
	if err != nil {
		t.Fatal(err)
	}
	if after.Digest == before.Digest {
		t.Fatalf("generation digest unchanged across a save (%q); the fixture did not mutate", after.Digest)
	}

	second := pipeline.Run(ctx, prompt, "")
	if len(second.Decisions) == 0 {
		t.Fatal("second run recorded no decisions; the View was not re-acquired")
	}
	view, err := store.AcquireView(ctx, "main")
	if err != nil {
		t.Fatalf("AcquireView after two runs: %v; a leaked View would still be borrowing", err)
	}
	defer view.Release()
	if got := view.Generation().Digest; got != after.Digest {
		t.Fatalf("view digest = %q, want the newest generation %q", got, after.Digest)
	}
}

// TestWhiffPipelineWhiffNeverFailsATurn is the tool face's contract: the hook is
// best-effort end to end, and a whiff that cannot answer degrades to an empty
// block rather than an error the client would have to handle. Both the ordinary
// path and the no-service path are checked, because the no-service path is what a
// face serving the hook with an unavailable Palace actually hits.
func TestWhiffPipelineWhiffNeverFailsATurn(t *testing.T) {
	pipeline, _, ctx := whiffPipelineFixture(t)

	payload, err := pipeline.Whiff(ctx, "what did we decide about the rendering pipeline roadmap?")
	if err != nil {
		t.Fatalf("Whiff returned %v, want nil: a whiff never fails a turn", err)
	}
	if payload.Hits == nil {
		t.Fatal("payload.Hits = nil, want an empty slice: an empty block is a normal result")
	}

	empty := NewWhiffPipeline(WhiffPipelineConfig{Log: slog.Default()})
	emptyPayload, emptyErr := empty.Whiff(ctx, "what did we decide about the rendering pipeline roadmap?")
	if emptyErr != nil {
		t.Fatalf("Whiff with no recall service returned %v, want nil", emptyErr)
	}
	if len(emptyPayload.Hits) != 0 {
		t.Fatalf("hits = %#v, want silence from a pipeline over no databases", emptyPayload.Hits)
	}
	if got := empty.Databases(); len(got) != 0 {
		t.Fatalf("Databases() = %v, want none", got)
	}
}

type waitForWhiffCancel struct{}

func (waitForWhiffCancel) Embed(string) ([]float32, error) { return nil, nil }
func (waitForWhiffCancel) EmbedBatch(ctx context.Context, _ []string) ([][]float32, error) {
	<-ctx.Done()
	return nil, ctx.Err()
}

type countedRecall struct {
	seam.PalaceRecallService
	calls int
}

func (r *countedRecall) RecallSingle(ctx context.Context, req seam.PalaceRecallSingleRequest) (seam.PalaceRecallPage, error) {
	r.calls++
	return r.PalaceRecallService.RecallSingle(ctx, req)
}

func (r *countedRecall) RecallMany(ctx context.Context, req seam.PalaceRecallManyRequest) (seam.PalaceRecallPage, error) {
	r.calls++
	return r.PalaceRecallService.RecallMany(ctx, req)
}

func TestWhiffPipelineCancellationDoesNotRetrieveAnchorFallback(t *testing.T) {
	pipeline, _, _ := whiffPipelineFixture(t)
	recall := &countedRecall{PalaceRecallService: pipeline.recall}
	pipeline.recall = recall
	pipeline.embedder = waitForWhiffCancel{}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Millisecond)
	defer cancel()

	observation := pipeline.Run(ctx, "ERR-42 explain why the rendering pipeline changed today", "")
	if ctx.Err() == nil || !observation.Degraded {
		t.Fatalf("context error=%v degraded=%v; want canceled degraded observation", ctx.Err(), observation.Degraded)
	}
	if recall.calls != 0 {
		t.Fatalf("recall calls=%d after cancellation; anchor fallback must not use canceled context", recall.calls)
	}
}

// TestWhiffPipelineNamesItsDatabasesExplicitly pins the explicit-scope rule at this seam:
// nothing here enumerates the catalog, so the databases a whiff reads are exactly
// the ones the composition root named, in that order.
func TestWhiffPipelineNamesItsDatabasesExplicitly(t *testing.T) {
	store, _ := recallTestStore(t)
	named := []string{"main", "second"}
	pipeline := NewWhiffPipeline(WhiffPipelineConfig{Recall: recallTestService(store), Source: store,
		Databases: named, Log: slog.Default()})

	got := pipeline.Databases()
	if strings.Join(got, ",") != strings.Join(named, ",") {
		t.Fatalf("Databases() = %v, want the named set %v in order", got, named)
	}
	// The returned slice is a copy: a caller mutating it must not change what the
	// pipeline reads.
	got[0] = "tampered"
	if again := pipeline.Databases(); again[0] != named[0] {
		t.Fatalf("Databases() = %v after caller mutation, want %v", again, named)
	}
	if fmt.Sprint(pipeline.Databases()) == fmt.Sprint(got) {
		t.Fatalf("Databases() returned the caller's own slice: %v", got)
	}
}
