package conversation

import (
	"context"
	"encoding/json"
	"errors"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type admissionFenceSink struct {
	jobs          *jobfiles.Store
	parent, child seam.OpaqueID
	seen          atomic.Bool
}

func (sink *admissionFenceSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	a, firstErr := sink.jobs.BeginDeleteVerification(string(sink.parent))
	if firstErr == nil {
		a.Cancel()
	}
	b, secondErr := sink.jobs.BeginDeleteVerification(string(sink.child))
	if secondErr == nil {
		b.Cancel()
	}
	if firstErr != nil && secondErr != nil {
		sink.seen.Store(true)
	}
}

// Exercise actual owned child admission with a blocked owner and an outer
// notification batch; no provider, host, or network activity is used.
func TestChildAdmissionFencesOwnersThroughNotifications(t *testing.T) {
	ctx := context.Background()
	s, parent, _ := rehomeFixture(t)
	oldAuthority := hub.standingAuthority()
	hub.setAuthority(config.NewAuthority(config.Defaults(), nil))
	t.Cleanup(func() { hub.setAuthority(oldAuthority) })
	s.SetWorkBindingValidator(func(context.Context, uint64, seam.WorkBindingIntent) error { return nil })
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "fixture", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	parentOrigin := seam.NewOpaqueID()
	if err := s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: parentOrigin, Producer: identity, Child: parent, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	binding := seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary, CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "payer"}
	command := seam.ChildCreateCommand{CommandID: seam.NewOpaqueID(), ProducerRevision: 1, ExpectedConfigRevision: 1, Source: parent, Destination: parent, ParentWorkOriginID: &parentOrigin,
		ChildStandingAgentID: seam.StandingAgentID, Binding: binding, Title: "Fixture child", Input: seam.TextContent("fixture")}
	prepared, err := prepareChildAdmission(command)
	if err != nil {
		t.Fatal(err)
	}
	outerCtx, flush := stateNotificationScope(ctx)
	defer flush()
	retained := make(chan seam.ChildAdmission, 1)
	retainRelease := make(chan struct{})
	entered, release := make(chan struct{}), make(chan struct{})
	ownerFailure := errors.New("synthetic owner activation failure")
	prepared.owner = &ChildAdmissionOwner{
		Retain: func(child seam.ChildAdmission) error { retained <- child; <-retainRelease; return nil },
		Activate: func(func() error) error {
			notifyStateContext(outerCtx, seam.StateTopicJobs, seam.StateScopeGlobal, 0)
			close(entered)
			<-release
			return ownerFailure
		},
	}
	type outcome struct {
		child seam.ChildAdmission
		err   error
	}
	done := make(chan outcome, 1)
	go func() {
		child, err := s.admitChildPrepared(outerCtx, producer, prepared, &binding, nil)
		done <- outcome{child, err}
	}()
	assertBusy := func(id seam.OpaqueID) {
		t.Helper()
		if verification, err := s.homes.Jobs.BeginDeleteVerification(string(id)); err == nil {
			verification.Cancel()
			t.Fatalf("deletion verification admitted during child owner work: %s", id)
		}
	}
	var child seam.ChildAdmission
	select {
	case child = <-retained:
	case got := <-done:
		t.Fatalf("admission ended before owner retention: %v", got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not reach its owner")
	}
	assertBusy(parentOrigin)
	assertBusy(child.WorkOriginID)
	close(retainRelease)
	select {
	case <-entered:
	case got := <-done:
		t.Fatalf("admission ended before owner activation: %v", got.err)
	case <-time.After(5 * time.Second):
		t.Fatal("admission did not reach activation")
	}
	assertBusy(parentOrigin)
	assertBusy(child.WorkOriginID)
	close(release)
	got := <-done
	if !errors.Is(got.err, ownerFailure) || got.child.WorkOriginID != child.WorkOriginID {
		t.Fatalf("activation result: %+v %v", got.child, got.err)
	}
	assertBusy(parentOrigin)
	assertBusy(child.WorkOriginID)
	previousSink := stateSink.Load()
	sink := &admissionFenceSink{jobs: s.homes.Jobs, parent: parentOrigin, child: child.WorkOriginID}
	s.SetStateChangeSink(sink)
	flush()
	stateSink.Store(previousSink)
	if !sink.seen.Load() {
		t.Fatal("deferred callback did not observe both owner operations")
	}
	for _, id := range []seam.OpaqueID{parentOrigin, child.WorkOriginID} {
		verification, err := s.homes.Jobs.BeginDeleteVerification(string(id))
		if err != nil {
			t.Fatalf("owner registration leaked after notifications: %s: %v", id, err)
		}
		verification.Cancel()
	}
	job, _, err := s.homes.Jobs.ReadRetained(string(child.WorkOriginID))
	if err != nil || job.Kind != childJobKind {
		t.Fatalf("retained child assignment missing: %+v %v", job, err)
	}
	before, err := s.childOriginList()
	if err != nil {
		t.Fatal(err)
	}
	parentJob, _, err := s.homes.Jobs.ReadRetained(string(parentOrigin))
	var retainedParent childOriginRecord
	if err != nil || json.Unmarshal(parentJob.Body, &retainedParent) != nil {
		t.Fatalf("read retained parent: %v", err)
	}
	retainedParent.Command.Title = "changed retained identity"
	parentJob.Body, err = json.Marshal(retainedParent)
	if err != nil {
		t.Fatal(err)
	}
	if err = s.homes.Jobs.Write(parentJob); err != nil {
		t.Fatal(err)
	}
	command.CommandID = seam.NewOpaqueID()
	changed, err := prepareChildAdmission(command)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.admitChildPrepared(ctx, producer, changed, &binding, nil); err != nil {
		t.Fatalf("a changed retained parent was refused: %v", err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	refreshed := st.origins[parentOrigin].Command.Title
	st.mu.Unlock()
	if refreshed != "changed retained identity" {
		t.Fatalf("the parent projection was not refreshed from the job file: %q", refreshed)
	}
	after, err := s.childOriginList()
	if err != nil || len(after) != len(before)+1 {
		t.Fatalf("the admitted child is missing: %d -> %d, %v", len(before), len(after), err)
	}
	verification, err := s.homes.Jobs.BeginDeleteVerification(string(parentOrigin))
	if err != nil {
		t.Fatalf("admitted parent leaked its operation: %v", err)
	}
	verification.Cancel()
}
