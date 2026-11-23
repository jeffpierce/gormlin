package conversation

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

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
