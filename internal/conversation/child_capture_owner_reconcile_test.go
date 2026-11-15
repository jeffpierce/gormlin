package conversation

import (
	"context"
	"encoding/json"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type captureReconcileSink struct {
	state  *childState
	result seam.OpaqueID
	seen   chan bool
}

func (sink *captureReconcileSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	if topic != seam.StateTopicJobs {
		return
	}
	if !childCloseoutMu.TryLock() {
		sink.seen <- false
		return
	}
	childCloseoutMu.Unlock()
	if !childCapturePending.TryLock() {
		sink.seen <- false
		return
	}
	childCapturePending.Unlock()
	if !sink.state.mu.TryLock() {
		sink.seen <- false
		return
	}
	_, found := sink.state.results[sink.result]
	sink.state.mu.Unlock()
	sink.seen <- found
}

// The original write succeeds; releasing the lease models a lost acknowledgement.
// No real provider, network or application UI is involved.
func pendingCaptureOwnerFixture(t *testing.T) (*Store, *homes.Homes, string, seam.WorkProducerIdentity, seam.ChildResultCaptureCommand, seam.ChildResultObservation, *childCapturePendingLease) {
	t.Helper()
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin := seam.NewOpaqueID()
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent"}
	producer := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: producer, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "source-operation", ReceiptID: "source-receipt"}
	cmd := seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: origin, ProducerRevision: 1, Source: source}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "result-receipt", ResultSequence: 1, ChildWorkOriginID: origin, Producer: producer, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: source}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, producer, cmd, obs, hold)
	childCloseoutMu.Unlock()
	hold.closeIfDetached()
	if err != nil || lease == nil {
		t.Fatalf("initial replacement: %v", err)
	}
	return s, h, root, producer, cmd, obs, lease
}

func TestPendingCaptureReconcilesAcrossSameRootAfterWrapperClose(t *testing.T) {
	ctx := context.Background()
	s, h, root, producer, cmd, obs, lease := pendingCaptureOwnerFixture(t)
	lease.release()
	if err := h.Jobs.Close(); err != nil {
		t.Fatal(err)
	}
	peerHomes, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	peer := NewStore(peerHomes, nil)
	if !peerHomes.Jobs.SameAuthority(h.Jobs) {
		t.Fatal("unresolved capture failed to retain original authority")
	}
	st, err := peer.children()
	if err != nil {
		t.Fatal(err)
	}
	sink := &captureReconcileSink{state: st, result: obs.ResultID, seen: make(chan bool, 2)}
	peer.SetStateChangeSink(sink)
	defer peer.SetStateChangeSink(nil)
	if err = peer.reconcilePendingChildCapture(ctx, root, producer, cmd); err != nil {
		t.Fatal(err)
	}
	select {
	case ok := <-sink.seen:
		if !ok {
			t.Fatal("notification ran before projection or under child/pending locks")
		}
	default:
		t.Fatal("confirmed result did not notify")
	}
	st.mu.Lock()
	got, found := st.results[obs.ResultID]
	st.mu.Unlock()
	if !found || got.ReceiptID != obs.ReceiptID || checkPendingChildCaptureOrigin(root, cmd.ChildWorkOriginID) != nil {
		t.Fatal("exact synced observation was not projected")
	}
	capability, err := peer.NewWorkProducer(ctx, producer, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	page, err := peer.ReadPendingChildResults(ctx, capability, 0, 10)
	if err != nil || len(page.Results) != 1 || page.Results[0].ResultID != obs.ResultID {
		t.Fatalf("confirmed result not visible on pending page: %+v %v", page, err)
	}
	_ = s
}

func TestPendingCaptureABAKeepsExactAttemptHeld(t *testing.T) {
	ctx := context.Background()
	s, h, root, producer, cmd, obs, lease := pendingCaptureOwnerFixture(t)
	snapshot, err := lease.snapshot()
	if err != nil {
		t.Fatal(err)
	}
	lease.release()
	peer, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	job, err := peer.Jobs.Read(string(cmd.ChildWorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	job.Cause = "intervening control"
	if err = peer.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	changed, err := peer.Jobs.Read(string(cmd.ChildWorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	matched, _, notify, err := peer.Jobs.ReplaceActiveIfUnchangedDeferred(ctx, changed, snapshot.Attempted)
	if notify != nil {
		notify()
	}
	if err != nil || !matched {
		t.Fatalf("restore exact bytes: %v %v", matched, err)
	}
	if err = s.reconcilePendingChildCapture(ctx, root, producer, cmd); err == nil {
		t.Fatal("ABA replacement was finalized")
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	_, projected := st.results[obs.ResultID]
	st.mu.Unlock()
	if projected || checkPendingChildCaptureOrigin(root, cmd.ChildWorkOriginID) == nil {
		t.Fatal("ABA result was published or dropped")
	}
	job, err = peer.Jobs.Read(string(cmd.ChildWorkOriginID))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if json.Unmarshal(job.Body, &rec) != nil || len(rec.Results) != 1 || rec.Results[0].ResultID != obs.ResultID || rec.Results[0].ReceiptID != obs.ReceiptID {
		t.Fatal("original result identity lost")
	}
	// Only the isolated fixture knows it is safe to release its synthetic hold.
	cleanup, found, err := claimPendingChildCapture(ctx, root, producer, cmd)
	if err != nil || !found {
		t.Fatalf("pending identity missing: %v %v", found, err)
	}
	cleanup.finishNoEffect()
}

func TestPendingCaptureNoEffectReleasesOriginalHold(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := NewStore(h, nil)
	origin := seam.NewOpaqueID()
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "agent"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "worker"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	if err = s.saveChildOrigin(childOriginRecord{Admission: seam.ChildAdmission{WorkOriginID: origin, Producer: identity, Child: child, Destination: parent}}); err != nil {
		t.Fatal(err)
	}
	root, err := s.childCapturePendingRoot()
	if err != nil {
		t.Fatal(err)
	}
	source := seam.ChildResultSource{Kind: childSourceConversation, OperationID: "operation", ReceiptID: "source"}
	cmd := seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: origin, ProducerRevision: 1, Source: source}
	obs := seam.ChildResultObservation{SchemaVersion: seam.ChildResultSchema, ResultID: "result", ReceiptID: "receipt", ResultSequence: 1, ChildWorkOriginID: origin, Producer: identity, Child: child, Parent: parent, Outcome: seam.OutcomeCompleted, Source: source}
	hold, err := beginPendingCaptureHold(h.Jobs, origin)
	if err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	job.Cause = "intervening change"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	childCloseoutMu.Lock()
	_, lease, err := s.captureResultInJob(ctx, root, identity, cmd, obs, hold)
	childCloseoutMu.Unlock()
	if err == nil || lease != nil || hold.retained.Load() || checkPendingChildCaptureOrigin(root, origin) != nil {
		hold.closeIfDetached()
		t.Fatalf("pre-write conflict did not clear no-effect attempt: %v", err)
	}
	hold.closeIfDetached()
	oldID := h.Jobs.AuthorityID()
	if err = h.Jobs.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if reopened.Jobs.AuthorityID() == oldID {
		t.Fatal("detached no-effect hold retained old authority")
	}
}

func TestStagedChildCaptureHoldsAreBoundedAndReleasable(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	pendingCaptureHolds.Lock()
	baseline := pendingCaptureHolds.count
	pendingCaptureHolds.Unlock()
	remaining := maxPendingChildCaptures - baseline
	if remaining < 1 {
		t.Fatal("no staged capture hold capacity for fixture")
	}
	holds := make([]*pendingCaptureHold, 0, remaining)
	defer func() {
		for _, hold := range holds {
			hold.close()
		}
	}()
	for i := 0; i < remaining; i++ {
		hold, e := beginPendingCaptureHold(h.Jobs, seam.OpaqueID(fmt.Sprintf("hold-%d", i)))
		if e != nil {
			t.Fatalf("hold %d: %v", i, e)
		}
		holds = append(holds, hold)
	}
	if extra, e := beginPendingCaptureHold(h.Jobs, "overflow"); e == nil || extra != nil {
		if extra != nil {
			extra.close()
		}
		t.Fatal("staged holds exceeded bound")
	}
	holds[0].close()
	extra, err := beginPendingCaptureHold(h.Jobs, "after-release")
	if err != nil {
		t.Fatalf("capacity not returned: %v", err)
	}
	extra.close()
}
