package conversation

import (
	"context"
	"errors"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestConversationModelChoiceCommandReplayReturnsOriginalAck(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choiceA := modelChoiceTestIntent("model-a")
	commandA := choiceCommand(f.owner, "choice-command-a", choiceA)
	ackA, err := f.store.SetConversationModelChoice(ctx, commandA)
	if err != nil || ackA.Revision != 1 || ackA.RouteModel == nil || ackA.RouteModel.VendorModelID != "model-a" {
		t.Fatalf("initial command did not return revision 1: %#v %v", ackA, err)
	}

	choiceB := modelChoiceTestIntent("model-b")
	ackB, err := f.store.SetConversationModelChoice(ctx, choiceCommand(f.owner, "choice-command-b", choiceB))
	if err != nil || ackB.Revision != 2 || ackB.RouteModel == nil || ackB.RouteModel.VendorModelID != "model-b" {
		t.Fatalf("later command did not replace the choice: %#v %v", ackB, err)
	}

	replayA, err := f.store.SetConversationModelChoice(ctx, commandA)
	if err != nil || !reflect.DeepEqual(replayA, ackA) {
		t.Fatalf("exact retry did not return the original ack: got %#v want %#v, err=%v", replayA, ackA, err)
	}
	refreshedObservation := commandA
	refreshedObservation.RouteModel.RouteGeneration = 9
	refreshedObservation.RouteModel.CredentialGeneration = 12
	refreshedObservation.RouteModel.ConfigurationRevision = 34
	refreshedObservation.RouteModel.ObservationID = "new-list-observation"
	refreshedAck, err := f.store.SetConversationModelChoice(ctx, refreshedObservation)
	if err != nil || !reflect.DeepEqual(refreshedAck, ackA) {
		t.Fatalf("refreshed observation was mistaken for a changed preference: got %#v want %#v, err=%v", refreshedAck, ackA, err)
	}
	current, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || current.Revision != 2 || current.RouteModel == nil || current.RouteModel.VendorModelID != "model-b" {
		t.Fatalf("retry rewrote the current preference: %#v %v", current, err)
	}
	assertModelChoiceAckCount(t, ctx, f.ledger, 2)

	changed := commandA
	changed.RouteModel = modelChoiceTestIntent("model-c")
	if _, err := f.store.SetConversationModelChoice(ctx, changed); !isConversationActionConflict(err) {
		t.Fatalf("changed intent reused the command ID: %v", err)
	}
	changedAccount := commandA
	changedAccount.RouteModel.AccountID = "account-other"
	if _, err := f.store.SetConversationModelChoice(ctx, changedAccount); !isConversationActionConflict(err) {
		t.Fatalf("changed account reused the command ID: %v", err)
	}
	changedPayer := commandA
	changedPayer.RouteModel.BillingLaneID = "payer-other"
	if _, err := f.store.SetConversationModelChoice(ctx, changedPayer); !isConversationActionConflict(err) {
		t.Fatalf("changed payer reused the command ID: %v", err)
	}
	changedTarget := commandA
	changedTarget.ConversationID = "different-conversation"
	if _, err := f.store.SetConversationModelChoice(ctx, changedTarget); !isConversationActionConflict(err) {
		t.Fatalf("changed conversation target reused the command ID: %v", err)
	}
	changedOwner := commandA
	changedOwner.Endpoint = f.observer.Endpoint
	if _, err := f.store.SetConversationModelChoice(ctx, changedOwner); !isConversationActionConflict(err) {
		t.Fatalf("different endpoint reused the command ID: %v", err)
	}
	assertModelChoiceAckCount(t, ctx, f.ledger, 2)

	path := f.ledger.Path()
	if err := f.ledger.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := ledger.Open(ctx, path, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = reopened.Close() })
	if _, _, err := reopened.Migrate(ctx); err != nil {
		t.Fatal(err)
	}
	reopenedStore := NewStore(reopened, nil)
	reopenedReplay, err := reopenedStore.SetConversationModelChoice(ctx, commandA)
	if err != nil || !reflect.DeepEqual(reopenedReplay, ackA) {
		t.Fatalf("reopened store lost the original ack: got %#v want %#v, err=%v", reopenedReplay, ackA, err)
	}
	current, err = reopenedStore.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || current.Revision != 2 || current.RouteModel == nil || current.RouteModel.VendorModelID != "model-b" {
		t.Fatalf("reopened retry changed the current preference: %#v %v", current, err)
	}
}

func TestPrincipalModelChoiceDefaultCommandReplayReturnsOriginalAck(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choiceA := modelChoiceTestIntent("default-a")
	commandA := seam.SetConversationModelDefaultCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "default-command-a", Endpoint: f.owner.Endpoint}, RouteModel: choiceA}
	ackA, err := f.store.SetConversationModelDefault(ctx, commandA)
	if err != nil || ackA.Revision != 1 || ackA.Source != "global_default" {
		t.Fatalf("initial default command did not return revision 1: %#v %v", ackA, err)
	}
	choiceB := modelChoiceTestIntent("default-b")
	_, err = f.store.SetConversationModelDefault(ctx, seam.SetConversationModelDefaultCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "default-command-b", Endpoint: f.owner.Endpoint}, RouteModel: choiceB})
	if err != nil {
		t.Fatal(err)
	}
	replayA, err := f.store.SetConversationModelDefault(ctx, commandA)
	if err != nil || !reflect.DeepEqual(replayA, ackA) {
		t.Fatalf("default retry did not return original ack: got %#v want %#v, err=%v", replayA, ackA, err)
	}
	current, err := f.store.ReadConversationModelDefault(ctx, f.owner.Endpoint)
	if err != nil || current.Revision != 2 || current.RouteModel == nil || current.RouteModel.VendorModelID != "default-b" {
		t.Fatalf("default retry rewrote the current preference: %#v %v", current, err)
	}

	wrongAction := choiceCommand(f.owner, "default-command-a", modelChoiceTestIntent("model-c"))
	if _, err := f.store.SetConversationModelChoice(ctx, wrongAction); !isConversationActionConflict(err) {
		t.Fatalf("command ID was accepted for a different action: %v", err)
	}
}

func TestModelChoiceCommandRejectsIDAlreadyUsedByMessageOperation(t *testing.T) {
	f := makeOrphanFixture(t, true)
	cmd := choiceCommand(f.owner, f.command.CommandID, modelChoiceTestIntent("model-a"))
	if _, err := f.store.SetConversationModelChoice(context.Background(), cmd); !isConversationActionConflict(err) {
		t.Fatalf("message operation command ID was reused for a model choice: %v", err)
	}
}

func choiceCommand(owner seam.AttachmentCoordinate, commandID seam.OpaqueID, choice seam.RouteModelIntent) seam.SetConversationModelChoiceCommand {
	return seam.SetConversationModelChoiceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: commandID, Endpoint: owner.Endpoint},
		AttachmentID: owner.AttachmentID, ExpectedAttachmentRevision: owner.AttachmentRevision,
		ConversationID: owner.ConversationID, RouteModel: choice}
}

func modelChoiceTestIntent(model string) seam.RouteModelIntent {
	return seam.RouteModelIntent{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "codex",
		CredentialReference: "cred-a", BillingLaneID: "payer-a", VendorModelID: model,
		ExecutionMode: seam.ExecutionModeOrdinary}
}

func assertModelChoiceAckCount(t *testing.T, ctx context.Context, l *ledger.Ledger, want int) {
	t.Helper()
	tx, err := l.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Close()
	var count int
	if err := tx.QueryRow(ctx, `SELECT count(*) FROM conversation_model_choice_commands`).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != want {
		t.Fatalf("command ACK rows=%d, want %d", count, want)
	}
}

func isConversationActionConflict(err error) bool {
	var typed seam.TypedError
	return errors.As(err, &typed) && typed.Code == seam.CodeConversationActionConflict
}
