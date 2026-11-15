package conversation

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestFreshChildCreationFencesDeleteAndRecovers(t *testing.T) {
	ctx := context.Background()
	s, parent, _ := rehomeFixture(t)
	oldAuthority := hub.standingAuthority()
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetPendingJobResultReader(func(context.Context, seam.OpaqueID) ([]string, error) { return nil, nil })
	s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	cmd := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture")}
	prepared, err := prepareChildAdmission(cmd)
	if err != nil {
		t.Fatal(err)
	}
	seen, release := make(chan seam.ChildAdmission, 1), make(chan struct{})
	reentrant := make(chan error, 1)
	ownerFailure := errors.New("synthetic uncertain owner retention")
	prepared.owner = &ChildAdmissionOwner{
		Retain: func(child seam.ChildAdmission) error {
			_, e := s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: child.Child.ConversationID, By: "operator"})
			reentrant <- e
			seen <- child
			<-release
			return ownerFailure
		},
		Activate: func(func() error) error { return errors.New("unexpected activation") },
	}
	done := make(chan error, 1)
	go func() { _, e := s.admitChildPrepared(ctx, producer, prepared, &binding, nil); done <- e }()
	var child seam.ChildAdmission
	select {
	case child = <-seen:
	case e := <-done:
		t.Fatalf("child owner exited before callback: %v", e)
	case <-time.After(5 * time.Second):
		t.Fatal("reentrant delete blocked child owner")
	}
	checkPending := func(e error) {
		t.Helper()
		var typed seam.TypedError
		if !errors.As(e, &typed) || typed.UnderlyingCause.Type != "child_creation_pending" {
			t.Fatalf("fresh child was not held by its creation owner: %v", e)
		}
	}
	checkPending(<-reentrant)
	_, err = s.DeleteConversation(ctx, seam.ConversationArchiveCommand{ConversationID: child.Child.ConversationID, By: "operator"})
	checkPending(err)
	_, err = s.ArchiveConversation(ctx, seam.ConversationArchiveCommand{ConversationID: child.Child.ConversationID, By: "operator"})
	checkPending(err)
	close(release)
	if err = <-done; !errors.Is(err, ownerFailure) {
		t.Fatalf("owner failure changed: %v", err)
	}
	if !childCreationPending(s.homes, child.Child.ConversationID) {
		t.Fatal("uncertain owner result lost its creation identity")
	}
	changed := child
	changed.ReceiptID = seam.NewOpaqueID()
	if err = s.RestoreRetainedChildOrigin(ctx, producer, cmd, changed); err == nil || !childCreationPending(s.homes, child.Child.ConversationID) {
		t.Fatalf("changed child admission escaped the pending identity: %v", err)
	}
	changed = child
	changed.Child.ConversationID = seam.NewOpaqueID()
	if err = s.RestoreRetainedChildOrigin(ctx, producer, cmd, changed); err == nil || !childCreationPending(s.homes, child.Child.ConversationID) {
		t.Fatalf("changed child conversation escaped the pending origin: %v", err)
	}
	if err = s.RestoreRetainedChildOrigin(ctx, producer, cmd, child); err != nil {
		t.Fatalf("recover original assignment: %v", err)
	}
	if childCreationPending(s.homes, child.Child.ConversationID) {
		t.Fatal("verified exact assignment did not release creation owner")
	}
}
