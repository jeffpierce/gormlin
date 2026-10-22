package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestModelChoicePrecedenceAndPrincipalDefault(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choice := seam.RouteModelIntent{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "codex",
		RouteGeneration: 3, CredentialReference: "cred-a", CredentialGeneration: 4, ConfigurationRevision: 8,
		BillingLaneID: "payer-a", VendorModelID: "codex-mini-latest", ExecutionMode: seam.ExecutionModeOrdinary,
		ObservationID: "obs-a"}
	storeCmd := seam.SetConversationModelChoiceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "save-conversation-choice", Endpoint: f.owner.Endpoint},
		AttachmentID: f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
		ConversationID: f.owner.ConversationID, RouteModel: choice}
	saved, err := f.store.SetConversationModelChoice(ctx, storeCmd)
	if err != nil || saved.Source != "saved" || saved.Revision != 1 || saved.RouteModel == nil || *saved.RouteModel != choice {
		t.Fatalf("conversation choice was not persisted: %#v %v", saved, err)
	}
	hydrated, err := f.store.HydrateConversation(ctx, f.owner)
	if err != nil || hydrated.ModelChoice == nil || hydrated.ModelChoice.Source != "saved" || hydrated.ModelChoice.RouteModel == nil || *hydrated.ModelChoice.RouteModel != choice {
		t.Fatalf("hydration did not join the saved model choice: %#v %v", hydrated.ModelChoice, err)
	}

	defaultChoice := choice
	defaultChoice.VendorModelID = "codex-default"
	defaultResult, err := f.store.SetConversationModelDefault(ctx, seam.SetConversationModelDefaultCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "save-global-default", Endpoint: f.owner.Endpoint}, RouteModel: defaultChoice})
	if err != nil || defaultResult.Source != "global_default" || defaultResult.Revision != 1 {
		t.Fatalf("principal default was not persisted: %#v %v", defaultResult, err)
	}
	read, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || read.Source != "saved" || read.RouteModel == nil || read.RouteModel.VendorModelID != choice.VendorModelID {
		t.Fatalf("saved conversation override did not take precedence: %#v %v", read, err)
	}

	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM conversation_model_choices WHERE conversation_id=?`, f.owner.ConversationID); err != nil {
		t.Fatal(err)
	}
	accepted := f.accepted
	accepted.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: choice}
	accepted.SelectedBinding = accepted.SelectedRouteModel.BindingProjection()
	raw, err := json.Marshal(accepted)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `UPDATE conversation_frames SET payload_json=? WHERE operation_id=? AND event_key='accepted'`, string(raw), f.accepted.OperationID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	agentChoice := choice
	agentChoice.VendorModelID = "agent-preference"
	agentRead, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, &agentChoice)
	if err != nil || agentRead.Source != "agent_preference" || agentRead.RouteModel == nil || agentRead.RouteModel.VendorModelID != "agent-preference" {
		t.Fatalf("agent preference did not precede global default: %#v %v", agentRead, err)
	}
	defaultRead, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || defaultRead.Source != "global_default" || defaultRead.RouteModel == nil || defaultRead.RouteModel.VendorModelID != "codex-default" {
		t.Fatalf("global default did not precede last used: %#v %v", defaultRead, err)
	}

	tx, err = f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.Exec(ctx, `DELETE FROM model_choice_defaults WHERE principal_id=?`, f.owner.Endpoint.PrincipalID); err != nil {
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
	lastUsed, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || lastUsed.Source != "last_used" || lastUsed.RouteModel == nil || lastUsed.RouteModel.VendorModelID != choice.VendorModelID {
		t.Fatalf("principal-wide last used intent was not projected: %#v %v", lastUsed, err)
	}
}

func TestModelChoicePersistsBeforeRuntimeObservation(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choice := seam.RouteModelIntent{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "codex",
		CredentialReference: "cred-a", BillingLaneID: "payer-a", VendorModelID: "codex-mini-latest",
		ExecutionMode: seam.ExecutionModeOrdinary}
	if choice.Complete() || !choice.SelectionComplete() {
		t.Fatalf("fixture must have operator intent without runtime observation: %#v", choice)
	}
	command := seam.SetConversationModelChoiceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "save-unobserved-choice", Endpoint: f.owner.Endpoint},
		AttachmentID: f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
		ConversationID: f.owner.ConversationID, RouteModel: choice}
	saved, err := f.store.SetConversationModelChoice(ctx, command)
	if err != nil || saved.Source != "saved" || saved.RouteModel == nil || *saved.RouteModel != choice {
		t.Fatalf("choice without observed generations/revision/id did not persist: %#v %v", saved, err)
	}
	defaulted, err := f.store.SetConversationModelDefault(ctx, seam.SetConversationModelDefaultCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "save-unobserved-default", Endpoint: f.owner.Endpoint}, RouteModel: choice})
	if err != nil || defaulted.Source != "global_default" || defaulted.RouteModel == nil || *defaulted.RouteModel != choice {
		t.Fatalf("choice without an observation did not persist as principal default: %#v %v", defaulted, err)
	}
}

func TestConversationEffortOverrideUsesExistingChoiceRowAndInheritsWhenEmpty(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choice := modelChoiceTestIntent("codex-mini-latest")
	if _, err := f.store.SetConversationModelChoice(ctx, choiceCommand(f.owner, "effort-route", choice)); err != nil {
		t.Fatal(err)
	}
	set := func(id, effort string) seam.ConversationModelChoice {
		t.Helper()
		value, err := f.store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{
			CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.OpaqueID(id), Endpoint: f.owner.Endpoint},
			AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
			ConversationID: f.owner.ConversationID, Effort: effort})
		if err != nil {
			t.Fatal(err)
		}
		return value
	}
	set("effort-high", "high")
	got, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || got.EffortOverride != "high" || got.Effort != "high" || got.RouteModel == nil || got.RouteModel.VendorModelID != choice.VendorModelID {
		t.Fatalf("effort override did not preserve the route choice: %#v %v", got, err)
	}
	set("effort-inherit", "")
	got, err = f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
	if err != nil || got.EffortOverride != "" || got.RouteModel == nil || got.RouteModel.VendorModelID != choice.VendorModelID {
		t.Fatalf("empty effort did not restore inheritance: %#v %v", got, err)
	}
}
