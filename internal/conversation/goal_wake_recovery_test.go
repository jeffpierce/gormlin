package conversation

import (
	"context"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Reopen the real transcript authority and process-local queue to exercise
// prepared replay, cursor continuity, and both durable claim boundaries.
func TestGoalWakeRecoveryAndVisibilityCursor(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	if err = store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "goal-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	target := seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate, Current: coordinate, ChainState: "current"}
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID}
	producer, err := store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	command := func(origin seam.InboxOrigin) seam.WakeCreateCommand {
		return seam.WakeCreateCommand{InboxOrigin: origin, InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
			Source: coordinate, Destination: coordinate, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"),
			Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	}
	first := command("goal")
	original, err := store.AdmitWake(ctx, producer, first, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	page, err := store.ReadPendingWakes(ctx, coordinate.StandingAgentID, coordinate.ConversationID, 0, 1)
	if err != nil || len(page.Wakes) != 1 || page.CursorVersion != seam.WakeVisibilityCursorVersion {
		t.Fatalf("first page: %+v %v", page, err)
	}
	oldCursor := page.ThroughSequence
	oldFlight, oldFrames := processFlight, frameStore
	t.Cleanup(func() { processFlight, frameStore = oldFlight, oldFrames })
	restart := func() *Store {
		processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
		frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}}
		fresh := NewStore(h, nil)
		if err := fresh.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
			t.Fatal(err)
		}
		return fresh
	}
	store = restart()
	producer, err = store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReadPendingWakes(ctx, coordinate.StandingAgentID, coordinate.ConversationID, oldCursor, 1); err == nil {
		t.Fatal("legacy cursor accepted without version")
	}
	other := command("wake")
	otherWake, err := store.AdmitInboxWake(ctx, producer, other)
	if err != nil {
		t.Fatal(err)
	}
	page, err = store.ReadPendingWakes(ctx, coordinate.StandingAgentID, coordinate.ConversationID, oldCursor, 1, seam.WakeVisibilityCursorVersion)
	if err != nil || len(page.Wakes) != 1 || page.Wakes[0].Admission.WorkOriginID != otherWake.WorkOriginID {
		t.Fatalf("continued page: %+v %v", page, err)
	}
	secondCursor := page.ThroughSequence
	obs, err := store.InspectGoalWakeRecovery(ctx, target, "goal", first.CommandID, original.WorkOriginID)
	if err != nil || obs.State != "safe" || !obs.Published {
		t.Fatalf("reopened preparation = %+v %v", obs, err)
	}
	restored, err := store.RestoreGoalWake(ctx, target, "goal", first.CommandID, original.WorkOriginID, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil || !reflect.DeepEqual(restored, original) {
		t.Fatalf("restored = %+v original=%+v err=%v", restored, original, err)
	}
	if _, found := journalFrameFor(original.OperationID, "work.queued"); found {
		t.Fatal("historical frame was fabricated in the new process")
	}
	page, err = store.ReadPendingWakes(ctx, coordinate.StandingAgentID, coordinate.ConversationID, secondCursor, 1, seam.WakeVisibilityCursorVersion)
	if err != nil || len(page.Wakes) != 1 || page.Wakes[0].Admission.WorkOriginID != original.WorkOriginID || page.ThroughSequence <= secondCursor {
		t.Fatalf("restored page: %+v %v", page, err)
	}
	items, err := store.PrepareInboxStart(ctx, coordinate.ConversationID)
	if err != nil {
		t.Fatal(err)
	}
	ids := make([]seam.OpaqueID, 0, len(items))
	for _, item := range items {
		ids = append(ids, item.ItemID)
	}
	if err = store.claimInboxStart(ctx, seam.SendCommand{ConversationID: coordinate.ConversationID, InboxItems: ids, InboxBatch: items, Input: seam.InboxContent(items)}, seam.NewOpaqueID()); err != nil {
		t.Fatal(err)
	}
	store = restart()
	obs, err = store.InspectGoalWakeRecovery(ctx, target, "goal", first.CommandID, original.WorkOriginID)
	if err != nil || obs.State != "claimed" {
		t.Fatalf("next-turn claim after restart = %+v %v", obs, err)
	}
	if _, err = store.RestoreGoalWake(ctx, target, "goal", first.CommandID, original.WorkOriginID, func(context.Context, seam.WakeAdmission) error { t.Fatal("claimed wake rebound"); return nil }); err == nil {
		t.Fatal("claimed wake restored")
	}
	// A distinct goal wake claimed by an existing operation's tool round is
	// equally uncertain after restart, even without an initial admission line.
	producer, err = store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	third := command("goal")
	wake, err := store.AdmitWake(ctx, producer, third, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.PrepareInboxTurn(ctx, seam.LiveControlTarget{OperationID: seam.NewOpaqueID(), Conversation: coordinate}, 0)
	if err != nil {
		t.Fatal(err)
	}
	store = restart()
	obs, err = store.InspectGoalWakeRecovery(ctx, target, "goal", third.CommandID, wake.WorkOriginID)
	if err != nil || obs.State != "claimed" {
		t.Fatalf("tool-round claim after restart = %+v %v", obs, err)
	}
	producer, err = store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	fourth := command("goal")
	withdrawn, err := store.AdmitWake(ctx, producer, fourth, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.EditInbox(ctx, seam.InboxMutation{AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: coordinate.ConversationID}, ItemID: withdrawn.WorkOriginID, ExpectedRevision: 1}, true); err != nil {
		t.Fatal(err)
	}
	store = restart()
	obs, err = store.InspectGoalWakeRecovery(ctx, target, "goal", fourth.CommandID, withdrawn.WorkOriginID)
	if err != nil || obs.State != "settled" {
		t.Fatalf("withdrawal after restart = %+v %v", obs, err)
	}
	if _, err = store.RestoreGoalWake(ctx, target, "goal", fourth.CommandID, withdrawn.WorkOriginID, func(context.Context, seam.WakeAdmission) error { t.Fatal("withdrawn wake rebound"); return nil }); err == nil {
		t.Fatal("withdrawn wake restored")
	}
}

// The saved publication is the app's own record of what it sent: a second
// receipt line wins over the first, a receipt split off from its admission is
// skipped, and a caller's older item id does not make the observation fail.
func TestGoalWakeRecoveryUsesNewestSavedCopy(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	store := NewStore(h, nil)
	if err = store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	coordinate, err := createRootWithTitleSource(ctx, "goal-agent", "Goal", "manual")
	if err != nil {
		t.Fatal(err)
	}
	target := seam.GoalTarget{StandingAgentID: coordinate.StandingAgentID, Original: coordinate, Current: coordinate, ChainState: "current"}
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: coordinate.StandingAgentID, ConversationID: coordinate.ConversationID}
	producer, err := store.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	first := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: "goal", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: coordinate, Destination: coordinate, ExpectedConfigRevision: 1, Input: seam.TextContent("continue"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}}
	original, err := store.AdmitWake(ctx, producer, first, func(context.Context, seam.WakeAdmission) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	oldFlight, oldFrames := processFlight, frameStore
	t.Cleanup(func() { processFlight, frameStore = oldFlight, oldFrames })
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	frameStore = &frameBook{byID: map[string][]seam.ConversationFrame{}, byKey: map[workFrameKey]seam.ConversationFrame{}}
	store = NewStore(h, nil)
	if err = store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
		t.Fatal(err)
	}
	// A receipt whose admission was never saved is a partial line: skipped.
	if err = store.appendGoalWakeFact(ctx, coordinate.ConversationID, goalWakeFact{Phase: "published", GoalID: "goal", CommandID: first.CommandID, ItemID: original.WorkOriginID}); err != nil {
		t.Fatal(err)
	}
	newest := original
	newest.ReceiptID = seam.NewOpaqueID()
	if err = store.appendGoalWakeFact(ctx, coordinate.ConversationID, goalWakeFact{Phase: "published", GoalID: "goal", CommandID: first.CommandID, ItemID: original.WorkOriginID, Wake: &newest}); err != nil {
		t.Fatal(err)
	}
	obs, err := store.InspectGoalWakeRecovery(ctx, target, "goal", first.CommandID, "an-older-item")
	if err != nil {
		t.Fatalf("inspect with duplicate receipts: %v", err)
	}
	if obs.State != "safe" || !obs.Published || obs.Wake.ReceiptID != newest.ReceiptID {
		t.Fatalf("observation = %+v, want the newest published receipt", obs)
	}
}
