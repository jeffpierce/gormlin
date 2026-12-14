package conversation

import (
	"context"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func rehomeOrdinaryWake(t *testing.T, s *Store, target seam.ConversationCoordinate) (*WorkProducer, seam.WakeAdmission) {
	t.Helper()
	ctx := context.Background()
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{InboxOrigin: "wake", CommandID: seam.NewOpaqueID(), ProducerRevision: 1, Source: target, Destination: target,
		ExpectedConfigRevision: 1, Input: seam.TextContent("unrelated"), Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}})
	if err != nil {
		t.Fatal(err)
	}
	return producer, wake
}

func waitRehomeIO(t *testing.T, s *Store, id seam.OpaqueID) {
	t.Helper()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		a := f.rehomeAttempts[id]
		return a != nil && a.ioBusy
	})
}

func TestBlockedWakeRehomeKeepsCursorAndStopResponsive(t *testing.T) {
	ctx := context.Background()
	s, from, to := rehomeFixture(t)
	wake := rehomeWake(t, s, from)
	rehomeWake(t, s, to)
	page, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, 0, 10)
	if err != nil || len(page.Wakes) != 1 {
		t.Fatalf("initial page: %+v %v", page, err)
	}
	third, err := createRootWithTitleSource(ctx, "other-agent", "Other", "manual")
	if err != nil {
		t.Fatal(err)
	}
	producer, otherWake := rehomeOrdinaryWake(t, s, third)
	f := s.flight()
	f.wakeSequenceMu.Lock()
	done := make(chan error, 1)
	go func() { _, err := s.MovePendingInbox(from.ConversationID, to.ConversationID); done <- err }()
	waitRehomeIO(t, s, wake.WorkOriginID)
	if _, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, page.ThroughSequence, 10, seam.WakeVisibilityCursorVersion); err == nil {
		f.wakeSequenceMu.Unlock()
		t.Fatal("cursor advanced across unresolved wake")
	}
	stop := make(chan error, 1)
	go func() {
		_, err := s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: otherWake.WorkOriginID, ProducerRevision: 1})
		stop <- err
	}()
	select {
	case err := <-stop:
		if err != nil {
			f.wakeSequenceMu.Unlock()
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		f.wakeSequenceMu.Unlock()
		t.Fatal("other Stop blocked on sequence allocation")
	}
	f.wakeSequenceMu.Unlock()
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("wake rehome stuck")
	}
	after, err := s.ReadPendingWakes(ctx, to.StandingAgentID, to.ConversationID, page.ThroughSequence, 10, seam.WakeVisibilityCursorVersion)
	if err != nil || len(after.Wakes) != 1 || after.Wakes[0].Admission.WorkOriginID != wake.WorkOriginID || after.Wakes[0].QueueSequence <= page.ThroughSequence {
		t.Fatalf("cursor after move: %+v %v", after, err)
	}
}
