package conversation

import (
	"context"
	"errors"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A capture holds the closeout lock across its job write. A second capture of
// the same result that waits for that lock returns its own context's error
// when that context ends, without waiting for the first write.
func TestCaptureWaitingOnCloseoutEndsWithItsContext(t *testing.T) {
	ctx := context.Background()
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	logs := &recordedLog{}
	s := NewStore(h, slog.New(logs))
	parent := seam.ConversationCoordinate{ConversationID: "parent", StandingAgentID: "parent-agent", HeadID: "head"}
	child := seam.ConversationCoordinate{ConversationID: "child", StandingAgentID: "child-agent", HeadID: "child-head"}
	identity := seam.WorkProducerIdentity{Kind: MessageWorkProducerKind, ResourceID: "resource", PrincipalID: "principal", ConversationID: parent.ConversationID, StandingAgentID: parent.StandingAgentID}
	origin := seam.NewOpaqueID()
	adm := seam.ChildAdmission{WorkOriginID: origin, OperationID: seam.NewOpaqueID(), Producer: identity, ProducerRevision: 1, Source: parent, Destination: parent, Child: child, CreatedAt: time.Now().UTC()}
	if err = s.saveChildOrigin(childOriginRecord{Admission: adm}); err != nil {
		t.Fatal(err)
	}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	stop, err := s.StopUnadmittedChild(ctx, producer, seam.ChildStopCommand{CommandID: "stop", ChildWorkOriginID: origin, ProducerRevision: 1})
	if err != nil || stop.Stop == nil {
		t.Fatalf("stop: %+v %v", stop, err)
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	command := seam.ChildResultCaptureCommand{CommandID: "capture", ChildWorkOriginID: origin, ProducerRevision: 1, Source: seam.ChildResultSource{Kind: childSourceStop, OperationID: stop.Stop.OperationID, ReceiptID: stop.Stop.ReceiptID}}

	// Park the first capture's job write: it takes the closeout lock, then
	// waits for childJobMu inside captureResultInJob.
	childJobMu.Lock()
	parked := true
	defer func() {
		if parked {
			childJobMu.Unlock()
		}
	}()
	first := make(chan error, 1)
	go func() {
		_, err := s.CaptureChildResult(ctx, producer, command)
		first <- err
	}()
	deadline := time.Now().Add(5 * time.Second)
	for {
		st.mu.Lock()
		allocated := st.resultSeq > 0
		st.mu.Unlock()
		if allocated {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the first capture did not reach its parked job write")
		}
		time.Sleep(5 * time.Millisecond)
	}

	waitCtx, cancel := context.WithTimeout(ctx, 500*time.Millisecond)
	defer cancel()
	second := make(chan error, 1)
	go func() {
		_, err := s.CaptureChildResult(waitCtx, producer, command)
		second <- err
	}()
	select {
	case err = <-second:
	case <-time.After(5 * time.Second):
		parked = false
		childJobMu.Unlock()
		<-second
		<-first
		t.Fatal("the second capture did not return after its context ended; it waited for the first capture's job write")
	}
	if !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("the second capture returned %v, want its context's deadline error", err)
	}
	attrs, ok := logs.find("conversation.child.closeout_wait_ended")
	if !ok || attrs["site"] != "capture_check" || attrs["child_origin_id"] != string(origin) {
		t.Fatalf("no closeout wait line for the second capture: %v %v", attrs, ok)
	}

	parked = false
	childJobMu.Unlock()
	if err = <-first; err != nil {
		t.Fatalf("the first capture failed after its write was released: %v", err)
	}
}
