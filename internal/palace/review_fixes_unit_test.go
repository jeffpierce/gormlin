package palace

// Tests for the two PR #16 review findings, verified through the logger with
// synthetic values: a decorated neighbors read writes one event naming the
// operator's final result, and a save failure that a stop races keeps its
// own cause on the run unit.

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// coverageLikeDecorator reads the inner service twice (stamped, then current)
// the way the coverage decorator retries, then serves or refuses.
type coverageLikeDecorator struct {
	inner  seam.PalaceSimilarityService
	log    *slog.Logger
	refuse error
}

func (d coverageLikeDecorator) SimilarityNeighbors(ctx context.Context, in seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	return ObserveSimilarityNeighbors(ctx, d.log, in, func(ctx context.Context) (seam.PalaceSimilarityNeighborsReply, error) {
		if _, err := d.inner.SimilarityNeighbors(ctx, in); err != nil {
			return seam.PalaceSimilarityNeighborsReply{}, err
		}
		retry := in
		retry.Freshness = seam.PalaceSimilarityFreshnessCurrent
		reply, err := d.inner.SimilarityNeighbors(ctx, retry)
		if err != nil || d.refuse != nil {
			return seam.PalaceSimilarityNeighborsReply{}, errors.Join(err, d.refuse)
		}
		return reply, nil
	})
}

func TestDecoratedNeighborsReadEndsInOneEventWithTheFinalResult(t *testing.T) {
	synthetic := seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Message: "synthetic coverage refusal",
		UnderlyingCause: seam.UnderlyingCause{Source: "palace.similarity", Type: "coverage_stamp_mismatch", Reason: "coverage_stamp_mismatch"}}
	cases := []struct {
		name      string
		refuse    error
		wantOut   seam.UnitOutcome
		wantCause string
	}{
		{name: "inner served, decorator refused", refuse: synthetic, wantOut: seam.UnitOutcomeRefused, wantCause: string(seam.CodeRouteUnavailable)},
		{name: "served after a retry", wantOut: seam.UnitOutcomeCompleted},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, logs := openUnitStore(t)
			a := similarityTestSaveMemory(t, store, "main", "save-a", "a")
			projection := NewSimilarityProjection(store, nil, similarityTestCohortReader(2), nil)
			t.Cleanup(func() { _ = projection.Close() })
			decorated := coverageLikeDecorator{inner: NewSimilarityService(store, projection), log: store.log, refuse: tc.refuse}
			_, err := decorated.SimilarityNeighbors(context.Background(), seam.PalaceSimilarityNeighborsRequest{Database: "main", MemoryID: a, Freshness: seam.PalaceSimilarityFreshnessStamped})
			if (err != nil) != (tc.refuse != nil) {
				t.Fatalf("read error = %v, want refusal %v", err, tc.refuse != nil)
			}
			events := logs.unitEvents(t, "palace.similarity.neighbors")
			if len(events) != 1 {
				t.Fatalf("neighbors events = %d, want exactly 1 for one operator read:\n%v", len(events), events)
			}
			ev := events[0]
			if ev[seam.KeyOutcome] != string(tc.wantOut) || ev["level"] != "INFO" {
				t.Fatalf("read ended %v at %v, want %s at INFO\n%v", ev[seam.KeyOutcome], ev["level"], tc.wantOut, ev)
			}
			if unitGroup(ev, "counts")["service_reads"] != float64(2) || unitGroup(ev, "fields")["freshness"] != string(seam.PalaceSimilarityFreshnessStamped) {
				t.Fatalf("event = %v, want service_reads=2 and the operator's requested freshness", ev)
			}
			if cause := unitGroup(ev, "cause"); tc.wantCause != "" && cause["code"] != tc.wantCause {
				t.Fatalf("cause = %v, want the decorator's refusal code %s", cause, tc.wantCause)
			}
		})
	}
}

func TestCheckpointFailureRacedByStopKeepsTheSaveCause(t *testing.T) {
	saveErr := errors.New("synthetic: snapshot checkpoint write failed")
	cp := indexCheckpoint{"main", "run-race", 7, "success_persist_failed", seam.PhaseCommit, "snapshot_save_failed", "synthetic runtime failure"}
	stopped, cancel := context.WithCancel(context.Background())
	cancel()
	cases := []struct {
		name        string
		ctx         context.Context
		err         error
		settleErr   error
		wantOut     seam.UnitOutcome
		wantLevel   string
		wantRuntime bool
	}{
		{name: "save failure raced by a stop", ctx: stopped, err: saveErr, wantOut: seam.UnitOutcomeFailed, wantLevel: "ERROR"},
		{name: "save failure, then settlement failure", ctx: stopped, err: saveErr, settleErr: errors.New("synthetic: settlement write failed"), wantOut: seam.UnitOutcomeFailed, wantLevel: "ERROR"},
		{name: "save failure with no stop", ctx: context.Background(), err: saveErr, wantOut: seam.UnitOutcomeFailed, wantLevel: "ERROR", wantRuntime: true},
		{name: "plain cancellation", ctx: stopped, err: context.Canceled, wantOut: seam.UnitOutcomeCancelled, wantLevel: "INFO"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, logs := openUnitStore(t)
			owner := NewIndexService(context.Background(), store)
			t.Cleanup(func() { _ = owner.Close() })
			_, unit := owner.startIndexRunUnit(context.Background(), cp.database, cp.runID, 1)
			settled := false
			settle := func() error {
				settled = true
				if tc.settleErr != nil {
					indexRunFailed(unit, "settlement_persist_failed", seam.PhaseCommit, "snapshot_save_failed", tc.settleErr)
					return tc.settleErr
				}
				indexRunSettled(unit, indexRun{RunID: cp.runID, State: indexStateStopped})
				return nil
			}
			owner.checkpointFailed(tc.ctx, unit, settle, cp, tc.err)
			unit.End(nil)

			if !settled && tc.ctx.Err() != nil {
				t.Fatal("a stopped attempt did not settle its run")
			}
			ev := onlyRunEvent(t, logs, cp.runID)
			if ev[seam.KeyOutcome] != string(tc.wantOut) || ev["level"] != tc.wantLevel {
				t.Fatalf("run ended %v at %v, want %s at %s\n%v", ev[seam.KeyOutcome], ev["level"], tc.wantOut, tc.wantLevel, ev)
			}
			fields, cause := unitGroup(ev, "fields"), unitGroup(ev, "cause")
			if tc.wantOut == seam.UnitOutcomeFailed {
				if cause["detail"] != saveErr.Error() || cause["type"] != cp.cause || fields["stage"] != cp.stage {
					t.Fatalf("cause = %v fields = %v, want the save failure's own cause at stage %s", cause, fields, cp.stage)
				}
			} else if cause != nil {
				t.Fatalf("a plain stop carried a cause: %v", cause)
			}
			if tc.ctx.Err() != nil && tc.wantOut == seam.UnitOutcomeFailed && fields["stopped_during_failure"] != true {
				t.Fatalf("fields = %v, want stopped_during_failure", fields)
			}
			if tc.settleErr != nil && fields["settlement_failure"] != tc.settleErr.Error() {
				t.Fatalf("fields = %v, want the settlement's own failure kept beside the cause", fields)
			}
			if got := owner.runtimeFailure(cp.database, cp.runID) != ""; got != tc.wantRuntime && tc.settleErr == nil {
				t.Fatalf("runtime failure marked = %v, want %v", got, tc.wantRuntime)
			}
		})
	}
}

// Second review of #16 at 4517600: a failed checkpoint's cause type is a
// stable token, not the error's text, and a partial end retained in Recent
// problems carries no provider-echoed record text.
func TestRunEventCauseTypeIsStableAndPartialCarriesNoRecordText(t *testing.T) {
	const echoed = "synthetic echoed record body: dinner with Sam at 7"
	t.Run("reconcile failure type", func(t *testing.T) {
		store, logs := openUnitStore(t)
		owner := NewIndexService(context.Background(), store)
		t.Cleanup(func() { _ = owner.Close() })
		_, unit := owner.startIndexRunUnit(context.Background(), "main", "run-reconcile", 1)
		cp := indexCheckpoint{"main", "run-reconcile", 3, "reconcile_failed", seam.PhaseReconciliation, "reconcile_failed", "synthetic runtime failure"}
		owner.checkpointFailed(context.Background(), unit, func() error { return nil }, cp, errors.New("synthetic: index target unavailable"))
		unit.End(nil)
		cause := unitGroup(onlyRunEvent(t, logs, "run-reconcile"), "cause")
		if cause["type"] != "reconcile_failed" || cause["detail"] != "synthetic: index target unavailable" {
			t.Fatalf("cause = %v, want stable type reconcile_failed with the error's text in detail", cause)
		}
	})
	for name, recordErr := range map[string]error{
		"typed provider error": seam.TypedError{Code: seam.CodeRouteUnavailable, Phase: seam.PhaseRouting, Message: echoed,
			UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: "embedding_http_400", Message: echoed, CauseChain: []string{echoed}}},
		"untyped provider error": fmt.Errorf("provider said %q: %w", echoed, errors.New(echoed)),
	} {
		t.Run(name, func(t *testing.T) {
			store, logs := openUnitStore(t)
			owner := NewIndexService(context.Background(), store)
			t.Cleanup(func() { _ = owner.Close() })
			_, unit := owner.startIndexRunUnit(context.Background(), "main", "run-partial", 1)
			indexRunCompleted(unit, indexRun{RunID: "run-partial", State: indexStateCompletedErrors, Failed: 1}, indexRecordCause(recordErr))
			unit.End(nil)
			ev := onlyRunEvent(t, logs, "run-partial")
			if ev[seam.KeyOutcome] != string(seam.UnitOutcomePartial) || ev["level"] != "ERROR" {
				t.Fatalf("run ended %v at %v, want partial at ERROR", ev[seam.KeyOutcome], ev["level"])
			}
			if cause := unitGroup(ev, "cause"); cause["type"] == nil || cause["type"] == "" || cause["phase"] == nil {
				t.Fatalf("cause = %v, want its type and phase kept", cause)
			}
			for _, rec := range logs.records(t) {
				if line, _ := json.Marshal(rec); strings.Contains(string(line), "dinner with Sam") {
					t.Fatalf("a retained record carries the provider-echoed record text: %s", line)
				}
			}
		})
	}
}
