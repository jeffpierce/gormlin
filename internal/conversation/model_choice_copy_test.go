package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDuplicateCopiesOnlySavedModelChoice(t *testing.T) {
	f := makeOrphanFixture(t, true)
	ctx := context.Background()
	choice := seam.RouteModelIntent{AccountID: "account-a", RouteInstanceID: "route-a", RouteTypeID: "codex",
		CredentialReference: "credential-a", BillingLaneID: "payer-a", VendorModelID: "codex-mini-latest",
		ExecutionMode: seam.ExecutionModeOrdinary}
	_, err := f.store.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "save-before-duplicate", Endpoint: f.owner.Endpoint},
		AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
		ConversationID: f.owner.ConversationID, RouteModel: choice,
	})
	if err != nil {
		t.Fatal(err)
	}
	read, err := f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	coordinate, err := coordinateTx(ctx, read, f.owner.ConversationID)
	_ = read.Close()
	if err != nil {
		t.Fatal(err)
	}
	duplicated, err := f.store.DuplicateConversation(ctx, seam.DuplicateConversationCommand{
		CatalogActionOwner: seam.CatalogActionOwner{CommandID: "duplicate-with-saved-choice", Endpoint: f.owner.Endpoint},
		AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
		ConversationID: f.owner.ConversationID, ExpectedHeadID: coordinate.HeadID,
		ExpectedConversationGeneration: coordinate.Generation,
	})
	if err != nil {
		t.Fatal(err)
	}
	if duplicated.Conversation.ConversationID == f.owner.ConversationID {
		t.Fatal("duplicate reused the source conversation")
	}

	read, err = f.ledger.BeginRead(ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var sourceJSON, childJSON, sourceEffort, childEffort, sourceTime, childTime string
	var sourceRevision, childRevision int64
	for _, row := range []struct {
		id       seam.OpaqueID
		json     *string
		effort   *string
		revision *int64
		updated  *string
	}{{f.owner.ConversationID, &sourceJSON, &sourceEffort, &sourceRevision, &sourceTime},
		{duplicated.Conversation.ConversationID, &childJSON, &childEffort, &childRevision, &childTime}} {
		if err := read.QueryRow(ctx, `SELECT choice_json,effort,revision,updated_at FROM conversation_model_choices WHERE conversation_id=?`, string(row.id)).
			Scan(row.json, row.effort, row.revision, row.updated); err != nil {
			t.Fatal(err)
		}
	}
	if sourceJSON != childJSON || sourceEffort != childEffort || sourceRevision != childRevision || sourceTime != childTime {
		t.Fatalf("duplicate did not preserve the exact saved model choice: source revision %d, child revision %d", sourceRevision, childRevision)
	}
}
