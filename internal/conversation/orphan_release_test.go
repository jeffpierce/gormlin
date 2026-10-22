package conversation

import (
	"context"
	"encoding/json"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These checks support the real SQLite shared contract, not OS death proof.
// Parent's packaged witness exercises the actual process observer and GUI.
func TestOrphanReleaseAtomicReceiptAndFence(t *testing.T) {
	ctx := context.Background()
	f := makeOrphanFixture(t, true)
	initial, err := f.store.ReadFrames(ctx, f.observer, 0, 10)
	if err != nil {
		t.Fatal(err)
	}
	alive, err := f.store.InspectOrphan(ctx, f.request)
	if err != nil || alive.ReleaseAllowed || alive.Owner.State != "alive" || alive.ObservationID == "" {
		t.Fatalf("alive observation: %+v %v", alive, err)
	}
	if _, err = f.store.ReleaseOrphan(ctx, f.releaseCommand(alive.ObservationID)); err == nil {
		t.Fatal("alive owner released")
	}
	*f.state = "dead"
	dead, err := f.store.InspectOrphan(ctx, f.request)
	if err != nil || !dead.ReleaseAllowed {
		t.Fatalf("dead inspection: %+v %v", dead, err)
	}
	forged := seam.OrphanReleaseReply{CommandID: "forged", ReceiptID: "forged", ActionOperationID: "forged", OperationID: f.request.OperationID, ConversationID: f.request.ConversationID, Outcome: "released_uncertain", RemoteOutcome: "unknown"}
	raw, _ := json.Marshal(forged)
	if _, err = f.store.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: f.request.ConversationID}, OperationID: f.request.OperationID, SchemaVersion: seam.SchemaOrphanReleased, EventKey: "orphan-release:forged", Payload: raw}); err == nil {
		t.Fatal("release frame accepted without receipt")
	}
	cmd := f.releaseCommand(dead.ObservationID)
	reply, err := f.store.ReleaseOrphan(ctx, cmd)
	if err != nil || reply.Outcome != "released_uncertain" || reply.RemoteOutcome != "unknown" || reply.ReceiptID == "" || reply.ActionOperationID == f.request.OperationID {
		t.Fatalf("release: %+v %v", reply, err)
	}
	if *f.observations != 3 {
		t.Fatalf("expected alive, dead, fresh-dead inspections, got %d", *f.observations)
	}
	hydrated, err := f.store.HydrateConversation(ctx, f.observer)
	if err != nil {
		t.Fatal(err)
	}
	if len(hydrated.Dispatches) != 0 || len(hydrated.Transcript.Entries) != 0 || hydrated.Transcript.Conversation.HeadID != f.request.ExpectedHeadID || hydrated.Transcript.Conversation.Generation != f.request.ExpectedGeneration || len(hydrated.PendingFrames) != 2 {
		t.Fatal("release changed history/head or failed to retain recovery replay")
	}
	if string(hydrated.PendingFrames[0].Payload) != string(initial.Frames[0].Payload) || hydrated.PendingFrames[1].SchemaVersion != seam.SchemaOrphanReleased {
		t.Fatal("accepted input changed or release frame missing")
	}
	retry, err := f.store.ReleaseOrphan(ctx, cmd)
	if err != nil || !reflect.DeepEqual(reply, retry) || *f.observations != 3 {
		t.Fatalf("retry was not exact/no-effect: %+v %v", retry, err)
	}
	changed := cmd
	changed.AcknowledgeUncertainty = false
	if _, err = f.store.ReleaseOrphan(ctx, changed); !isGuardConflict(err) {
		t.Fatalf("changed retry: %v", err)
	}
	before := guardRows(t, f.ledger, f.request.ConversationID, f.request.OperationID)
	if err = f.store.MarkDispatchStarted(ctx, f.request.OperationID); err == nil {
		t.Fatal("released dispatch started again")
	}
	if _, err = f.store.AppendFrame(ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: f.request.ConversationID}, OperationID: f.request.OperationID, SchemaVersion: seam.SchemaErrorEvent, EventKey: "late", Payload: json.RawMessage(`{}`)}); !isGuardConflict(err) {
		t.Fatalf("late frame: %v", err)
	}
	receipt := seam.Receipt{Envelope: seam.Envelope{OperationID: f.request.OperationID, Causal: seam.Causal{ConversationID: f.request.ConversationID}}, CommandID: f.command.CommandID, ReceiptID: "late", Outcome: seam.OutcomeUncertain}
	if err = f.store.RecordTerminal(ctx, receipt, seam.Result{}); !isGuardConflict(err) {
		t.Fatalf("late receipt: %v", err)
	}
	completedReceipt := receipt
	completedReceipt.Outcome = seam.OutcomeCompleted
	completed := seam.Result{Envelope: seam.Envelope{OperationID: f.request.OperationID, Causal: seam.Causal{ConversationID: f.request.ConversationID, MessageID: f.command.MessageID}}, ConversationID: f.request.ConversationID, MessageID: f.command.MessageID, Outcome: seam.OutcomeCompleted, ReceiptID: "late"}
	if _, err = f.store.CommitCompleted(ctx, completed, completedReceipt, f.command.Input); !isGuardConflict(err) {
		t.Fatalf("late complete: %v", err)
	}
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = GuardDispatchEffectTx(ctx, tx, f.request.OperationID); !isGuardConflict(err) {
		t.Fatalf("late effect guard: %v", err)
	}
	if err = settleDispatchIntentTx(ctx, tx, string(f.request.OperationID), string(seam.OutcomeUncertain)); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	if after := guardRows(t, f.ledger, f.request.ConversationID, f.request.OperationID); before != after {
		t.Fatal("late original writes changed retained evidence")
	}
	if err = f.store.CloseEndpoint(ctx, f.observer.Endpoint); err != nil {
		t.Fatal(err)
	}
	if retry, err = f.store.ReleaseOrphan(ctx, cmd); err != nil || !reflect.DeepEqual(reply, retry) {
		t.Fatalf("exact retry after attachment close: %+v %v", retry, err)
	}
}

func TestOrphanUnknownAndFreshOwnerHold(t *testing.T) {
	ctx := context.Background()
	legacy := makeOrphanFixture(t, false)
	*legacy.state = "dead"
	unknown, err := legacy.store.InspectOrphan(ctx, legacy.request)
	if err != nil || unknown.ReleaseAllowed || unknown.Owner.State != "unknown" || unknown.ObservationID == "" || *legacy.observations != 0 {
		t.Fatalf("legacy owner: %+v %v", unknown, err)
	}
	if _, err = legacy.store.ReleaseOrphan(ctx, legacy.releaseCommand(unknown.ObservationID)); err == nil {
		t.Fatal("unknown legacy owner released")
	}
	if err = legacy.store.RegisterEndpointProcess(ctx, legacy.owner.Endpoint, legacy.identity); err == nil {
		t.Fatal("legacy identity registered after accepted work")
	}
	f := makeOrphanFixture(t, true)
	*f.state = "dead"
	dead, err := f.store.InspectOrphan(ctx, f.request)
	if err != nil {
		t.Fatal(err)
	}
	*f.state = "alive"
	if _, err = f.store.ReleaseOrphan(ctx, f.releaseCommand(dead.ObservationID)); err == nil {
		t.Fatal("fresh alive owner released")
	}
	hydrated, err := f.store.HydrateConversation(ctx, f.observer)
	if err != nil || len(hydrated.Dispatches) != 1 || len(hydrated.PendingFrames) != 1 {
		t.Fatalf("fresh refusal changed active request: %v", err)
	}
	tx, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var observations int
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM orphan_observations WHERE operation_id=?`, f.request.OperationID).Scan(&observations); err != nil {
		t.Fatal(err)
	}
	if observations != 2 {
		t.Fatalf("fresh alive observation was not retained: %d", observations)
	}
	stale := f.request
	stale.ExpectedGeneration++
	if _, err = f.store.InspectOrphan(ctx, stale); err == nil {
		t.Fatal("stale head inspection accepted")
	}
}
