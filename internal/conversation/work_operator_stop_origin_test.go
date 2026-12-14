package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A live Stop addresses the child's latest invocation by its origin. The
// producer the in-memory origin was registered under is not asked: the retained
// assignment the caller read names the child.
func TestLiveChildStopIgnoresTheOriginsRegisteredProducer(t *testing.T) {
	s, producer, dispatch, _, _ := workStopFixture(t)
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	other := st.origins[dispatch.command.WorkOriginID]
	st.mu.Unlock()
	origin, operation := seam.NewOpaqueID(), seam.NewOpaqueID()
	other.Admission.WorkOriginID = origin
	other.Admission.CommandID = seam.NewOpaqueID()
	other.Admission.OperationID = seam.NewOpaqueID()
	other.Admission.ReceiptID = seam.NewOpaqueID()
	if err = s.saveChildOrigin(other); err != nil {
		t.Fatal(err)
	}
	if err = admitDispatchIntent(dispatchIntent{OperationID: string(operation), CommandID: string(seam.NewOpaqueID()), ConversationID: string(other.Admission.Child.ConversationID), CommandJSON: "{}", State: "accepted", Active: true}); err != nil {
		t.Fatal(err)
	}
	work.mu.Lock()
	work.invocations[origin] = []workInvocationStored{{OperationID: string(operation), Invocation: seam.WorkInvocation{WorkOriginID: origin, Sequence: 1, Accepted: seam.Accepted{Envelope: seam.Envelope{OperationID: operation}}}}}
	entry := work.origins[origin]
	entry.producer.ResourceID = "another-resource"
	work.origins[origin] = entry
	work.mu.Unlock()
	t.Cleanup(func() {
		work.mu.Lock()
		delete(work.origins, origin)
		delete(work.invocations, origin)
		delete(work.stops, origin)
		work.mu.Unlock()
		journal.mu.Lock()
		delete(journal.intents, string(operation))
		journal.mu.Unlock()
		workAdmissionBoundaries.Delete(origin)
	})
	reply, err := s.StopChildWorkForOrigin(context.Background(), producer, "stop-live", origin)
	if err != nil || reply.Disposition != "cancel_requested" || reply.Invocation == nil || reply.Invocation.Accepted.OperationID != operation {
		t.Fatalf("stop with a different in-memory origin producer: %+v %v", reply, err)
	}
}
