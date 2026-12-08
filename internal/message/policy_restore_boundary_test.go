package message

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A context_compaction park whose pending request no longer matches its
// boundary digest is summary state that does not load: decode throws the
// summary away and the restored turn compacts again. A dispatch park, whose
// pending request is sent as is, still refuses the mismatch.

const boundaryMismatch = "boundary digest does not match its pending request"

// corruptPendingInput changes only pending.input, by hand; canonical, outer,
// the cursor and the checkpoint metadata (its boundary digest) stay as written.
func corruptPendingInput(t *testing.T, checkpoint seam.PolicyParkCheckpoint) seam.PolicyParkCheckpoint {
	t.Helper()
	var state policyCheckpointState
	if err := json.Unmarshal(checkpoint.State, &state); err != nil {
		t.Fatal(err)
	}
	state.Pending.Input = seam.TextContent("hand-corrupted pending input")
	raw, err := json.Marshal(state)
	if err != nil {
		t.Fatal(err)
	}
	checkpoint.State = raw
	return checkpoint
}

func TestCorruptedPendingSummaryParkIsDiscardedAtDecode(t *testing.T) {
	r, preps := parkedRun(t, fixedWindow(4096), 0, fullCapsAfterFirst)
	written := preps[parkOf(t, r, compactRetry)].Checkpoint
	state, err := decodePolicyCheckpoint(corruptPendingInput(t, written))
	if written.Phase != "context_compaction" || err != nil || state.Summary != nil || state.Outer == nil ||
		state.summaryDiscarded == nil || !strings.Contains(state.summaryDiscarded.Error(), boundaryMismatch) {
		t.Fatalf("compact park with a corrupted pending request: phase %s, err %v, summary kept %v, discarded %v",
			written.Phase, err, state.Summary != nil, state.summaryDiscarded)
	}
	t.Logf("writer-produced compact park, pending.input corrupted: decoded, summary discarded: %v", state.summaryDiscarded)
	dispatch, err := makePolicyParkPreparation(r.job, "dispatch-park",
		policyCheckpointState{Canonical: *state.Outer, Pending: *state.Outer, Stream: policyStreamState{StreamID: "stream"}})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = decodePolicyCheckpoint(dispatch.Checkpoint); err != nil {
		t.Fatalf("untouched dispatch park: %v", err)
	}
	if _, err = decodePolicyCheckpoint(corruptPendingInput(t, dispatch.Checkpoint)); err == nil || !strings.Contains(err.Error(), boundaryMismatch) {
		t.Fatalf("a dispatch park with a corrupted pending request must still refuse: %v", err)
	}
	t.Logf("dispatch park, pending.input corrupted: refused as before: %v", err)
}

// claimParkStore hands RestorePolicyPark one claimed park and its runtime, and
// qualifies the provider runtime the restored turn selects again.
type claimParkStore struct {
	*discardParkStore
	claim   seam.PolicyParkContinuation
	runtime seam.PolicyParkRuntime
}

func (s *claimParkStore) ClaimPolicyPark(context.Context, seam.OpaqueID, seam.OpaqueID) (seam.PolicyParkContinuation, error) {
	return s.claim, nil
}

func (s *claimParkStore) ReadPolicyParkRuntime(context.Context, seam.OpaqueID, seam.OpaqueID, seam.OpaqueID) (seam.PolicyParkRuntime, error) {
	return s.runtime, nil
}

func (*claimParkStore) QualifyPolicyProviderRuntime(context.Context, seam.UsageAttribution, seam.ConfigRevision, seam.NativeHomeAffinity) error {
	return nil
}

// Through the real RestorePolicyPark (the call whose error the host logs as
// policypark.recovery_pending) and dispatcher: the INFO discard line names the
// mismatch, one fresh summary runs, the parked request is never sent, and the
// turn completes.
func TestCorruptedPendingSummaryParkCompactsAgainAndCompletes(t *testing.T) {
	f := newDiscardRestore(t, func(*policySummaryCursor) {}, false)
	job := f.job
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: job.op.operationID, TraceID: job.op.traceID,
		ConfigRevision: job.op.configRevision, CreatedAt: time.Now().UTC()},
		CommandID: job.cmd.CommandID, StandingAgentID: job.cmd.StandingAgentID, ConversationID: job.cmd.ConversationID,
		ConversationHeadID: job.cmd.ConversationHeadID, ExpectedConversationGeneration: job.cmd.ExpectedConversationGeneration,
		MessageID: job.cmd.MessageID, SelectedBinding: testBinding(), RequestSettings: job.op.requestSettings,
		Workspace: &seam.AcceptedWorkspace{ConversationID: job.cmd.ConversationID, Path: t.TempDir()}}
	store := &claimParkStore{discardParkStore: f.store,
		claim: seam.PolicyParkContinuation{ParkID: "park", Checkpoint: corruptPendingInput(t, f.park), Command: job.cmd, Accepted: accepted},
		runtime: seam.PolicyParkRuntime{GeneralSettings: job.op.generalSettings, WorkingTurns: job.working,
			WorkingRevision: job.working.Revision, StreamID: "stream"}}
	f.a.store, f.a.policyParks, f.a.journal, f.a.usageStore = store, true, &boundedFrameJournal{}, &parkRecorder{}
	f.a.usageMetadata = map[seam.OpaqueID]seam.UsageBindingMetadata{testBindingID: job.provider.metadata}
	if err := f.a.RestorePolicyPark(context.Background(), job.op.operationID, "park", f.sink); err != nil {
		t.Fatalf("the park did not restore (the host would log policypark.recovery_pending): %v", err)
	}
	// The operation has ended once the authority says so; its result reaches
	// the sink earlier, while the turn's end line may still be being written.
	select {
	case op := <-f.terminal:
		if op != job.op.operationID {
			t.Fatalf("operation %s ended, want the restored %s", op, job.op.operationID)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the restored turn did not finish")
	}
	summaries, turns, parked := 0, 0, 0
	for _, req := range f.requests {
		switch {
		case req.Purpose != "context_compaction":
			turns++
		case f.isParked(req):
			parked++
		default:
			summaries++
		}
	}
	_, _, results, failures := f.sink.snapshot()
	if summaries != 1 || parked != 0 || turns != 1 || len(results) != 1 || results[0].Outcome != seam.OutcomeCompleted || len(failures) != 0 {
		t.Fatalf("want one fresh summary and a completed turn: %d fresh summaries, %d parked sent, %d turn calls, results %v, failures %v\n%s",
			summaries, parked, turns, results, failures, f.logs.String())
	}
	lines := joinLogLines(f.logs.String(), "message: parked summary discarded")
	if len(lines) != 1 || !strings.Contains(lines[0], "level=INFO") || !strings.Contains(lines[0], "stage=decode") ||
		!strings.Contains(lines[0], boundaryMismatch) {
		t.Fatalf("want one INFO discard line naming the mismatch: %v", lines)
	}
	t.Logf("%s", lines[0])
	t.Logf("%d fresh summary, %d parked request sent, %d turn call, outcome %s", summaries, parked, turns, results[0].Outcome)
}

// A parked summary request that was sent before the summary failed no longer
// reports that no provider request was sent; the code is unchanged.
func TestSentParkedSummaryFailureSaysItWasSent(t *testing.T) {
	f := newDiscardRestore(t, func(*policySummaryCursor) {}, true)
	if _, _, parked := f.run(t); parked != 1 {
		t.Fatalf("the parked request was sent %d times", parked)
	}
	_, _, _, failures := f.sink.snapshot()
	if len(failures) != 1 {
		t.Fatalf("failures %v", failures)
	}
	failure := failures[0].Error
	if failure.Code != seam.CodeProtocolUnqualified || strings.Contains(failure.Message, "No provider request was sent") ||
		!strings.Contains(failure.Message, "sent its saved summary request") ||
		!strings.Contains(failure.UnderlyingCause.Message, "provider refused the parked chunk") {
		t.Fatalf("sent case: code %s, message %q, cause %q", failure.Code, failure.Message, failure.UnderlyingCause.Message)
	}
	t.Logf("%s: %s (cause %q)", failure.Code, failure.Message, failure.UnderlyingCause.Message)
}
