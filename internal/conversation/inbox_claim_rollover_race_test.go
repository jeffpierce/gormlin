package conversation

import (
	"context"
	"errors"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func waitClaimCondition(t *testing.T, f func() bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for !f() {
		if time.Now().After(deadline) {
			t.Fatal("timed out waiting for claim owner")
		}
		runtime.Gosched()
	}
}

// A claim being written and a rollover do not wait for or refuse each other: the
// rollover arms its fence while the claim's disk write is pending, both finish,
// and the claimed items stay on the predecessor (only pending items move).
func TestClaimInProgressDoesNotRefuseRollover(t *testing.T) {
	s, from, items := claimFixture(t)
	rollover := rolloverGateIntent(from)
	cmd, op := claimCommand(from, items), seam.NewOpaqueID()
	files := s.transcriptFiles
	unlockConv1 := files.lockConv(string(from.ConversationID), "test")
	policyEntered, releasePolicy := make(chan struct{}), make(chan struct{})
	s.inboxSourcePolicy = func(context.Context, seam.InboxItem) (string, error) {
		close(policyEntered)
		<-releasePolicy
		return "", nil
	}
	claimDone := make(chan error, 1)
	go func() { claimDone <- s.claimInboxStart(context.Background(), cmd, op) }()
	select {
	case <-policyEntered:
	case <-time.After(5 * time.Second):
		unlockConv1()
		t.Fatal("claim policy did not start")
	}
	close(releasePolicy)
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		r := f.inbox[items[0].ItemID]
		return r != nil && r.claim != nil && r.claim.ioBusy
	})
	rolloverDone := make(chan error, 1)
	go func() { _, err := s.CommitContextRollover(context.Background(), rollover); rolloverDone <- err }()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		return f.rolloverFences[from.ConversationID] == rollover
	})
	unlockConv1()
	var claimErr, rolloverErr error
	select {
	case claimErr = <-claimDone:
	case <-time.After(5 * time.Second):
		t.Fatal("claim stuck")
	}
	select {
	case rolloverErr = <-rolloverDone:
	case <-time.After(5 * time.Second):
		t.Fatal("rollover stuck")
	}
	if claimErr != nil {
		t.Fatalf("claim refused by a rollover: %v", claimErr)
	}
	if rolloverErr != nil {
		t.Fatalf("rollover refused by a claim: %v", rolloverErr)
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "preparing" || got.OperationID != op || got.ConversationID != from.ConversationID {
			t.Fatalf("claimed input: %+v", got)
		}
	}
}

// A claim attempt that failed and was never finished does not hold a rollover
// back: it is released in memory and the rollover commits.
func TestRolloverProceedsPastUnresolvedClaim(t *testing.T) {
	s, from, items := claimFixture(t)
	rollover := rolloverGateIntent(from)
	f := s.flight()
	scope, flush := stateNotificationScope(context.Background())
	f.mu.Lock()
	attempt, err := s.beginInboxClaimLocked(scope, f, items, seam.NewOpaqueID(), "next_turn", 0)
	if err == nil {
		attempt.aborting = true // the injected unresolved claim
	}
	f.mu.Unlock()
	flush()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = s.CommitContextRollover(context.Background(), rollover); err != nil {
		t.Fatalf("rollover refused for an unresolved claim: %v", err)
	}
	claimSettleWG.Wait()
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" || got.ConversationID == from.ConversationID {
			t.Fatalf("released input should have moved with the rollover: %+v", got)
		}
	}
}
func TestRolloverOwnerWinsBeforeClaim(t *testing.T) {
	s, from, items := claimFixture(t)
	rollover := rolloverGateIntent(from)
	cmd, op := claimCommand(from, items), seam.NewOpaqueID()
	files := s.transcriptFiles
	unlockConv2 := files.lockConv(string(from.ConversationID), "test")
	rolloverDone := make(chan error, 1)
	go func() { _, err := s.CommitContextRollover(context.Background(), rollover); rolloverDone <- err }()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		armed := f.rolloverFences[from.ConversationID] == rollover
		f.mu.Unlock()
		return armed
	})
	claimDone := make(chan error, 1)
	go func() { claimDone <- s.claimInboxStart(context.Background(), cmd, op) }()
	select {
	case err := <-claimDone:
		if err == nil {
			unlockConv2()
			t.Fatal("claim crossed rollover fence")
		}
	case <-time.After(5 * time.Second):
		unlockConv2()
		t.Fatal("claim stuck")
	}
	unlockConv2()
	select {
	case err := <-rolloverDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("rollover stuck")
	}
	if _, ok := dispatchIntentFor(string(op)); ok {
		t.Fatal("refused claim installed a dispatch")
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.ConversationID == from.ConversationID || got.State != "pending" {
			t.Fatalf("rehomed input: %+v", got)
		}
	}
}

func TestBlockedClaimIOAllowsOtherWakeStop(t *testing.T) {
	ctx := context.Background()
	s, from, items := claimFixture(t)
	other, err := createRootWithTitleSource(ctx, "other-agent", "Other", "manual")
	if err != nil {
		t.Fatal(err)
	}
	identity := seam.WorkProducerIdentity{Kind: GoalCommandWorkProducerKind, ResourceID: seam.NewOpaqueID(), PrincipalID: "p", StandingAgentID: other.StandingAgentID, ConversationID: other.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{InboxOrigin: "wake", CommandID: seam.NewOpaqueID(), ProducerRevision: 1,
		Source: other, Destination: other, ExpectedConfigRevision: 1, Input: seam.TextContent("pending"),
		Binding: seam.WorkBindingIntent{ModelBindingID: "binding", AccountID: "account", RouteInstanceID: "route", RouteTypeID: "type", CredentialReferenceID: "credential", CredentialSourceID: "source", BillingLaneID: "lane", VendorModelID: "model", ExecutionMode: seam.ExecutionModeOrdinary}})
	if err != nil {
		t.Fatal(err)
	}
	files := s.transcriptFiles
	unlockConv3 := files.lockConv(string(from.ConversationID), "test")
	claimDone := make(chan error, 1)
	go func() { claimDone <- s.claimInboxStart(ctx, claimCommand(from, items), seam.NewOpaqueID()) }()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		r := f.inbox[items[0].ItemID]
		return r != nil && r.claim != nil && r.claim.ioBusy
	})
	stopDone := make(chan error, 1)
	go func() {
		reply, err := s.StopWake(ctx, producer, seam.WakeStopCommand{CommandID: seam.NewOpaqueID(), WakeWorkOriginID: wake.WorkOriginID, ProducerRevision: 1})
		if err == nil && reply.Disposition != "stopped" {
			err = errors.New("wake was not stopped")
		}
		stopDone <- err
	}()
	select {
	case err := <-stopDone:
		if err != nil {
			unlockConv3()
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		unlockConv3()
		t.Fatal("other wake stop blocked behind claim disk I/O")
	}
	unlockConv3()
	select {
	case err := <-claimDone:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("claim stuck")
	}
}

func TestBlockedClaimCancellationDoesNotDispatch(t *testing.T) {
	s, from, items := claimFixture(t)
	cmd, op := claimCommand(from, items), seam.NewOpaqueID()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	files := s.transcriptFiles
	unlockConv4 := files.lockConv(string(from.ConversationID), "test")
	done := make(chan error, 1)
	go func() {
		done <- s.BeginDispatch(ctx, cmd, seam.Accepted{Envelope: seam.Envelope{OperationID: op, ConfigRevision: seam.ConfigRevisionInt(1)}})
	}()
	waitClaimCondition(t, func() bool {
		f := s.flight()
		f.mu.Lock()
		defer f.mu.Unlock()
		r := f.inbox[items[0].ItemID]
		return r != nil && r.claim != nil && r.claim.ioBusy
	})
	cancel()
	unlockConv4()
	select {
	case err := <-done:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("cancel result: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("cancelled claim did not settle")
	}
	if _, exists := dispatchIntentFor(string(op)); exists {
		t.Fatal("cancelled claim installed a dispatch")
	}
	for _, item := range items {
		got, ok := s.ReadInboxItem(item.ItemID)
		if !ok || got.State != "pending" {
			t.Fatalf("cancelled input: %+v", got)
		}
	}
}
