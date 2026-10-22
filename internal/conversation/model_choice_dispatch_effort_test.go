package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDispatchAdmissionRemembersModelWithoutClearingChatEffort(t *testing.T) {
	for _, failedBeforeEffect := range []bool{false, true} {
		name := "active reservation"
		if failedBeforeEffect {
			name = "settled before effect"
		}
		t.Run(name, func(t *testing.T) {
			f := makeOrphanFixture(t, true)
			ctx := context.Background()
			// The fixture's starter reservation is unrelated to this admission.
			settleFixtureDispatch(t, ctx, f, string(seam.OutcomeFailed))
			f.store.SetCurrentEndpoint(f.owner.Endpoint)
			if _, err := f.store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{
				CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.owner.Endpoint},
				AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
				ConversationID: f.owner.ConversationID, Effort: "high",
			}); err != nil {
				t.Fatal(err)
			}
			choice := modelChoiceTestIntent("codex-mini-latest")
			cmd, accepted := newEffortDispatchAttempt(f, choice)
			if err := f.store.BeginDispatch(ctx, cmd, accepted); err != nil {
				t.Fatalf("dispatch admission failed: %v", err)
			}
			if failedBeforeEffect {
				settleAcceptedDispatch(t, ctx, f, accepted.OperationID, string(seam.OutcomeFailed))
			}
			got, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
			if err != nil || got.RouteModel == nil || *got.RouteModel != choice || got.EffortOverride != "high" {
				t.Fatalf("admitted model memory changed the Chat effort override: %#v, %v", got, err)
			}
			if !failedBeforeEffect {
				settleAcceptedDispatch(t, ctx, f, accepted.OperationID, string(seam.OutcomeFailed))
			}
			cleared, err := f.store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{
				CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.owner.Endpoint},
				AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
				ConversationID: f.owner.ConversationID,
			})
			if err != nil || cleared.EffortOverride != "" {
				t.Fatalf("explicit inherit did not clear the Chat override: %#v, %v", cleared, err)
			}
		})
	}
}

func TestAcceptedWorkSeedsRouteChoiceOnlyWhenNoSavedChoiceExists(t *testing.T) {
	for _, saved := range []bool{false, true} {
		name := "seeds accepted route"
		if saved {
			name = "preserves saved route and effort"
		}
		t.Run(name, func(t *testing.T) {
			f := makeOrphanFixture(t, true)
			ctx := context.Background()
			settleFixtureDispatch(t, ctx, f, string(seam.OutcomeFailed))
			if _, err := f.store.SetConversationModelEffort(ctx, seam.SetConversationModelEffortCommand{
				CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.owner.Endpoint},
				AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
				ConversationID: f.owner.ConversationID, Effort: "high",
			}); err != nil {
				t.Fatal(err)
			}
			workChoice := modelChoiceTestIntent("sonnet-worker")
			want := workChoice
			if saved {
				want = modelChoiceTestIntent("operator-saved")
				if _, err := f.store.SetConversationModelChoice(ctx, seam.SetConversationModelChoiceCommand{
					CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.owner.Endpoint},
					AttachmentID:       f.owner.AttachmentID, ExpectedAttachmentRevision: f.owner.AttachmentRevision,
					ConversationID: f.owner.ConversationID, RouteModel: want,
				}); err != nil {
					t.Fatal(err)
				}
			}
			cmd := f.command
			cmd.CommandID, cmd.MessageID = seam.NewOpaqueID(), seam.NewOpaqueID()
			cmd.Origin = &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: f.owner,
				Work: &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: f.owner.Endpoint.PrincipalID}}}
			accepted := f.accepted
			accepted.Envelope = seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID(),
				TraceID: seam.NewOpaqueID(), ConfigRevision: seam.ConfigRevisionInt(9), CreatedAt: time.Now().UTC()}
			accepted.CommandID, accepted.MessageID = cmd.CommandID, cmd.MessageID
			accepted.State = seam.AcceptanceAccepted
			accepted.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: workChoice}
			accepted.SelectedBinding = accepted.SelectedRouteModel.BindingProjection()
			tx, err := f.ledger.BeginWrite(ctx)
			if err != nil {
				t.Fatal(err)
			}
			if err = f.store.persistDispatchAdmissionTx(ctx, tx, cmd, accepted, false); err != nil {
				tx.Rollback()
				t.Fatal(err)
			}
			if err = tx.Commit(); err != nil {
				t.Fatal(err)
			}
			got, err := f.store.ReadConversationModelChoice(ctx, f.owner.Endpoint, f.owner.ConversationID, nil)
			if err != nil || got.Source != "saved" || got.RouteModel == nil || *got.RouteModel != want || got.EffortOverride != "high" {
				t.Fatalf("accepted work route choice = %#v, want=%#v effort=high, err=%v", got, want, err)
			}
		})
	}
}

func newEffortDispatchAttempt(f orphanFixture, choice seam.RouteModelIntent) (seam.SendCommand, seam.Accepted) {
	cmd := f.command
	cmd.CommandID, cmd.MessageID = seam.NewOpaqueID(), seam.NewOpaqueID()
	cmd.Origin = &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: f.owner}
	accepted := f.accepted
	accepted.Envelope = seam.Envelope{SchemaVersion: seam.SchemaAccepted, OperationID: seam.NewOpaqueID(), CreatedAt: time.Now().UTC()}
	accepted.CommandID, accepted.MessageID = cmd.CommandID, cmd.MessageID
	accepted.State, accepted.ReceiptID = seam.AcceptanceAccepted, seam.NewOpaqueID()
	accepted.SelectedRouteModel = &seam.RouteModelCoordinate{RouteModelIntent: choice}
	accepted.SelectedBinding = accepted.SelectedRouteModel.BindingProjection()
	return cmd, accepted
}

func settleFixtureDispatch(t *testing.T, ctx context.Context, f orphanFixture, outcome string) {
	t.Helper()
	settleAcceptedDispatch(t, ctx, f, f.accepted.OperationID, outcome)
}

func settleAcceptedDispatch(t *testing.T, ctx context.Context, f orphanFixture, operationID seam.OpaqueID, outcome string) {
	t.Helper()
	tx, err := f.ledger.BeginWrite(ctx)
	if err != nil {
		t.Fatal(err)
	}
	if err = settleDispatchIntentTx(ctx, tx, string(operationID), outcome); err != nil {
		tx.Rollback()
		t.Fatal(err)
	}
	if err = tx.Commit(); err != nil {
		t.Fatal(err)
	}
}
