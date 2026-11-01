package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// restartStore stands in for the next process: the in-process registry and
// dispatch journal are empty, the transcripts on disk are all that is left.
func restartStore(t *testing.T, root string) *Store {
	t.Helper()
	policyHolds.mu.Lock()
	policyHolds.holds, policyHolds.rulings = map[seam.OpaqueID]*policyHold{}, map[seam.OpaqueID]*policyRuling{}
	policyHolds.mu.Unlock()
	journal.mu.Lock()
	journal.intents = map[string]*dispatchIntent{}
	journal.mu.Unlock()
	log := slog.New(slog.DiscardHandler)
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, log)
	if err = store.EnableTranscriptFiles(root); err != nil {
		t.Fatal(err)
	}
	store.EnablePolicyParks()
	store.SetCurrentEndpoint(seam.SurfaceEndpoint{EndpointID: seam.NewOpaqueID(), PrincipalID: seam.NewOpaqueID(), HostID: seam.NewOpaqueID()})
	return store
}

func admitHeldTurn(t *testing.T, store *Store, before bool) (conversation, operation, park seam.OpaqueID) {
	t.Helper()
	ctx := context.Background()
	conversation, operation, park = seam.NewOpaqueID(), seam.NewOpaqueID(), seam.NewOpaqueID()
	input := seam.Content{}
	accepted := seam.Accepted{Envelope: seam.Envelope{OperationID: operation, ConfigRevision: seam.ConfigRevisionInt(3)},
		State: seam.AcceptanceAccepted, ConversationID: conversation, Input: &input, CommandID: seam.NewOpaqueID()}
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.transcriptFiles.AppendAdmission(ctx, string(conversation), string(operation), 1, raw, seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
		t.Fatal(err)
	}
	view := seam.UsageAttemptView{Outcome: "held", Reason: "request_limit", Attribution: seam.UsageAttribution{
		AttemptID: park, OperationID: operation, ConversationID: conversation, AdmittedAt: time.Now().UTC()}}
	checkpoint := seam.PolicyParkCheckpoint{OperationID: operation, PendingAttemptID: park, Phase: "dispatch", BeforeProviderRequest: before}
	if err = store.CreatePolicyPark(ctx, view, seam.PolicyParkPreparation{Checkpoint: checkpoint}); err != nil {
		t.Fatal(err)
	}
	return conversation, operation, park
}

func resultOutcome(t *testing.T, store *Store, conversation, operation seam.OpaqueID) (outcome, cause string) {
	t.Helper()
	results, _, _, err := store.transcriptFiles.TerminalResults(context.Background(), string(conversation))
	if err != nil {
		t.Fatal(err)
	}
	for _, r := range results {
		if r.OperationID == string(operation) {
			var body seam.Result
			if err = json.Unmarshal(r.Result, &body); err != nil {
				t.Fatal(err)
			}
			return string(body.Outcome), body.Error.UnderlyingCause.Type
		}
	}
	return "", ""
}

// A hold taken before any provider request survives a restart with its
// ruling and is left alone by the sweep; one taken after a provider step is
// closed, with the stop named on the interrupted turn.
func TestPolicyHoldsAcrossARestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "transcripts")
	first := restartStore(t, root)
	conv, op, park := admitHeldTurn(t, first, true)
	laterConv, laterOp, laterPark := admitHeldTurn(t, first, false)
	if _, err := first.BeginPolicyParkRuling(context.Background(), seam.PolicyParkRulingCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID()}, ParkID: park, Action: seam.PolicyParkSendOnce}); err != nil {
		t.Fatal(err)
	}

	next := restartStore(t, root)
	if err := next.SettleInterruptedDispatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	page, err := next.ReadPolicyParks(context.Background(), seam.PolicyParkQuery{})
	if err != nil {
		t.Fatal(err)
	}
	if len(page.Items) != 1 || page.Items[0].ParkID != park || page.Items[0].State != "ready" {
		t.Fatalf("restored holds = %+v, want only the pre-request hold, ruled ready", page.Items)
	}
	if outcome, _ := resultOutcome(t, next, conv, op); outcome != "" {
		t.Fatalf("a restored hold's turn was settled %q", outcome)
	}
	if outcome, cause := resultOutcome(t, next, laterConv, laterOp); outcome != "interrupted" || cause != holdStopAfterProviderStep {
		t.Fatalf("post-step hold turn = %q/%q, want interrupted/%s", outcome, cause, holdStopAfterProviderStep)
	}
	if _, err = next.ReadPolicyParkSignal(context.Background(), laterOp, laterPark); err == nil {
		t.Fatal("the closed hold is still answerable")
	}
	if signal, err := next.ReadPolicyParkSignal(context.Background(), op, park); err != nil || signal.Resume == nil {
		t.Fatalf("restored ruling signal = %+v, %v", signal, err)
	}

	again := restartStore(t, root)
	if err = again.SettleInterruptedDispatches(context.Background()); err != nil {
		t.Fatal(err)
	}
	if page, _ = again.ReadPolicyParks(context.Background(), seam.PolicyParkQuery{}); len(page.Items) != 1 {
		t.Fatalf("second restart holds = %d, want the one open hold again", len(page.Items))
	}
}
