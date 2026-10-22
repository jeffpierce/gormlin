package conversation

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type fixedDispatchActivity struct{ active bool }

func (f fixedDispatchActivity) IsOperationActive(context.Context, seam.OpaqueID) (bool, error) {
	return f.active, nil
}

func TestBeginDispatchKeepsLiveAndHealsVanishedReservation(t *testing.T) {
	f := makeOrphanFixture(t, true)
	f.store.SetCurrentEndpoint(f.owner.Endpoint)
	ctx := context.Background()

	newAttempt := func(commandID, operationID string) (seam.SendCommand, seam.Accepted) {
		cmd := f.command
		cmd.CommandID = seam.OpaqueID(commandID)
		cmd.MessageID = seam.OpaqueID(commandID + "-message")
		cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.owner}
		accepted := f.accepted
		accepted.Envelope = seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.OpaqueID(operationID), CreatedAt: time.Now().UTC()}
		accepted.CommandID, accepted.MessageID = cmd.CommandID, cmd.MessageID
		accepted.State = seam.AcceptanceAccepted
		accepted.ReceiptID = seam.OpaqueID(operationID + "-receipt")
		return cmd, accepted
	}

	f.store.SetDispatchActivityReader(fixedDispatchActivity{active: true})
	cmd, accepted := newAttempt("live-command", "live-operation")
	err := f.store.BeginDispatch(ctx, cmd, accepted)
	if err == nil || !strings.Contains(err.Error(), "still running") {
		t.Fatalf("live operation was not preserved as busy: %v", err)
	}

	f.store.SetDispatchActivityReader(fixedDispatchActivity{active: false})
	cmd, accepted = newAttempt("next-command", "next-operation")
	choice := seam.RouteModelIntent{AccountID: "account", RouteInstanceID: "route", RouteTypeID: "codex", RouteGeneration: 1,
		CredentialReference: "cred", CredentialGeneration: 1, ConfigurationRevision: 1, BillingLaneID: "payer",
		VendorModelID: "codex-mini-latest", ExecutionMode: seam.ExecutionModeOrdinary, ObservationID: "observation"}
	accepted.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: choice}
	accepted.SelectedBinding = accepted.SelectedRouteModel.BindingProjection()
	if err = f.store.BeginDispatch(ctx, cmd, accepted); err != nil {
		t.Fatalf("vanished reservation did not heal before next send: %v", err)
	}
	modelChoice, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || modelChoice.Source != "saved" || modelChoice.RouteModel == nil || *modelChoice.RouteModel != choice {
		t.Fatalf("GUI admission did not save the exact accepted route model: %#v %v", modelChoice, err)
	}
	var active, receipts, uncertain int
	tx, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM dispatch_intents WHERE operation_id='original-operation' AND active=1`).Scan(&active); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM receipts WHERE operation_id='original-operation'`).Scan(&receipts); err != nil {
		t.Fatal(err)
	}
	if err = tx.QueryRow(ctx, `SELECT count(*) FROM operations WHERE operation_id='original-operation' AND state='uncertain'`).Scan(&uncertain); err != nil {
		t.Fatal(err)
	}
	if active != 0 || receipts != 1 || uncertain != 1 {
		t.Fatalf("vanished reservation not reconciled: active=%d receipts=%d uncertain=%d", active, receipts, uncertain)
	}
}
