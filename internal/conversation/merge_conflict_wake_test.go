package conversation

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMergeConflictWakeRecoversPendingAndNeverReplaysClaim(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	newStore := func() *Store {
		s := NewStore(h, nil)
		if err := s.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := newStore()
	owner, err := createRootWithTitleSource(ctx, "orchestrator", "Orchestrator", "manual")
	if err != nil {
		t.Fatal(err)
	}
	oldFlight, oldFrames := processFlight, frameStore
	t.Cleanup(func() { processFlight, frameStore = oldFlight, oldFrames })
	restart := func() {
		processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
		frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}}
		s = newStore()
	}
	cmd := seam.WakeCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: owner, ExpectedConfigRevision: 1,
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type",
			CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary},
		Input: seam.TextContent("durable conflict")}
	var beforeQualification func() error
	admit := func(want string) seam.WakeAdmission {
		t.Helper()
		got, status, err := s.AdmitMergeConflictWake(ctx, "principal", cmd, false, seam.ConversationCoordinate{}, func(_ context.Context, dest seam.ConversationCoordinate) error {
			if dest != owner {
				t.Fatalf("wake routed to %v, want %v", dest, owner)
			}
			if beforeQualification != nil {
				return beforeQualification()
			}
			return nil
		})
		if err != nil || status != want {
			t.Fatalf("admission disposition = %q, want %q, err=%v", status, want, err)
		}
		return got
	}
	pending := func(id seam.OpaqueID) []seam.InboxItem {
		t.Helper()
		items, err := s.PrepareInboxStart(ctx, owner.ConversationID)
		if err != nil || (id == "" && len(items) != 0) || (id != "" && (len(items) != 1 || items[0].ItemID != id)) {
			t.Fatalf("pending = %+v, want %q, err=%v", items, id, err)
		}
		return items
	}
	first := admit("pending")
	if again := admit("pending"); !reflect.DeepEqual(first, again) {
		t.Fatalf("reconnect changed wake receipt: %+v vs %+v", first, again)
	}
	pending(first.WorkOriginID)
	restart()
	if restored := admit("pending"); !reflect.DeepEqual(first, restored) {
		t.Fatalf("pending recovery changed wake receipt: %+v vs %+v", first, restored)
	}
	items := pending(first.WorkOriginID)
	ids, operation := []seam.OpaqueID{first.WorkOriginID}, seam.NewOpaqueID()
	claim := func(operation seam.OpaqueID) error {
		return s.claimInboxStart(ctx, seam.SendCommand{ConversationID: owner.ConversationID, InboxItems: ids,
			InboxBatch: items, Input: seam.InboxContent(items)}, operation)
	}
	operatorItem := seam.NewOpaqueID()
	beforeQualification = func() error {
		_, err := s.SubmitInbox(ctx, seam.InboxSubmit{AttachmentCoordinate: seam.AttachmentCoordinate{
			ConversationID: owner.ConversationID, Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal"}},
			ItemID: operatorItem, Mode: "interrupt", Content: seam.TextContent("new operator input")})
		return err
	}
	if err := claim(seam.NewOpaqueID()); admissionErrorCause(err) != "inbox_batch_changed" {
		t.Fatalf("a newer Send now did not fence the prepared wake: %v", err)
	}
	beforeQualification = nil
	if _, err := s.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: owner.ConversationID},
		ItemID: operatorItem, ExpectedRevision: 1}, true); err != nil {
		t.Fatal(err)
	}
	claimSettleWG.Wait()
	items = pending(first.WorkOriginID)
	if err := claim(operation); err != nil {
		t.Fatal(err)
	}
	admit("pending") // a live preparing claim can still abort
	if err := s.settleInboxClaimAdmission(ctx, ids, operation, true); err != nil {
		t.Fatal(err)
	}
	admit("claimed")
	pending("")
	restart()
	if recovered := admit("claimed"); !reflect.DeepEqual(first, recovered) {
		t.Fatalf("claim recovery changed wake receipt: %+v vs %+v", first, recovered)
	}
	pending("")
}
