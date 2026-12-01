package message

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type mismatchedWorkingJournal struct{ *fakeStore }

func (j *mismatchedWorkingJournal) AppendWorkingTurns(_ context.Context, request seam.WorkingTurnAppend) (uint64, error) {
	return request.ExpectedRevision + 1, nil
}

func TestOrdinaryAppendKeepsSequenceAndRestoresParkAfterJournalReplay(t *testing.T) {
	journal := &mismatchedWorkingJournal{fakeStore: newFakeStore()}
	var logs strings.Builder
	a := &Authority{store: journal, log: slog.New(slog.NewJSONHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})),
		live: &liveControlOwner{invocations: map[seam.OpaqueID]*liveInvocation{}}}
	working := &seam.WorkingTurnSequence{Revision: 2, Turns: []seam.WorkingTurn{{Sequence: 0, Role: seam.WorkingTurnUser, Content: seam.TextContent("user")}}}
	job := &dispatchJob{op: &opState{operationID: "operation"}, usageAttemptIDs: []seam.OpaqueID{"previous-attempt"},
		working: working, binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary}}

	if err := a.ordinaryRecordRound(context.Background(), job, working, seam.TextContent("assistant").Blocks); err != nil {
		t.Fatalf("successful durable append was refused: %v", err)
	}
	if len(working.Turns) != 2 || working.Turns[1].Sequence != 1 || working.Revision != 1 {
		t.Fatalf("append did not retain sequence-coherent state: revision=%d turns=%+v", working.Revision, working.Turns)
	}
	var diagnostic map[string]any
	for _, line := range strings.Split(strings.TrimSpace(logs.String()), "\n") {
		if err := json.Unmarshal([]byte(line), &diagnostic); err == nil && diagnostic["cause_type"] == "working_turn_revision_mismatch" {
			break
		}
	}
	if diagnostic["level"] != "WARN" || diagnostic["turn_sequence"] != float64(1) || diagnostic["returned_revision"] != float64(3) {
		t.Fatalf("journal replay mismatch lost its warning and evidence: %s", logs.String())
	}

	prepared, err := makePolicyParkPreparation(job, "pending-attempt", policyCheckpointState{
		Pending:   policyRequestState{Input: seam.TextContent("pending")},
		Canonical: policyRequestState{WorkingTurns: working},
		Stream:    policyStreamState{StreamID: "stream"},
	})
	if err != nil || prepared.Checkpoint.WorkingRevision != 1 {
		t.Fatalf("park checkpoint did not retain working sequence: checkpoint=%+v err=%v", prepared.Checkpoint, err)
	}
	state, err := decodePolicyCheckpoint(prepared.Checkpoint)
	if err != nil {
		t.Fatal(err)
	}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: "operation"}, Workspace: &seam.AcceptedWorkspace{Path: "."}, RequestSettings: &seam.ModelRequestSettings{}}
	restored, err := restoredPolicyJob(seam.PolicyParkContinuation{ParkID: "pending-attempt", Checkpoint: prepared.Checkpoint, Accepted: accepted},
		state, seam.PolicyParkRuntime{WorkingTurns: working}, &fakeSink{})
	if err != nil || restored.working == nil || restored.working.Revision != 1 || len(restored.working.Turns) != 2 {
		t.Fatalf("parked continuation could not restore sequence-coherent turns: job=%+v err=%v", restored, err)
	}
}
