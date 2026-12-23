package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A schedule's run is admitted again when its first admission failed late or
// its process ended before the queueing was recorded. The repeat returns the
// wake in the inbox, also the one a restart puts back.
func TestRepeatedHeartbeatAdmissionQueuesOnce(t *testing.T) {
	ctx := context.Background()
	s, target, _ := rehomeFixture(t)
	identity := seam.WorkProducerIdentity{Kind: heartbeatOccurrenceProducer, ResourceID: "occurrence", PrincipalID: "p", StandingAgentID: target.StandingAgentID, ConversationID: target.ConversationID}
	producer, err := s.NewWorkProducer(ctx, identity, func(context.Context, seam.WorkProducerIdentity, int64) error { return nil })
	if err != nil {
		t.Fatal(err)
	}
	admit := func() seam.OpaqueID {
		t.Helper()
		wake, err := s.AdmitInboxWake(ctx, producer, seam.WakeCreateCommand{CommandID: "occurrence", ProducerRevision: 1, Source: target, Destination: target,
			ExpectedConfigRevision: 1, Input: seam.TextContent("report")})
		if err != nil {
			t.Fatal(err)
		}
		return wake.WorkOriginID
	}
	first := admit()
	if again := admit(); again != first {
		t.Fatalf("a repeat was queued as %s beside %s", again, first)
	}
	processFlight = &flightMemory{inbox: map[seam.OpaqueID]*inboxRecord{}, wakes: map[seam.OpaqueID]*wakeRecord{}}
	if again := admit(); again != first {
		t.Fatalf("a repeat after a restart was queued as %s beside %s", again, first)
	}
	items, err := s.PrepareInboxStart(ctx, target.ConversationID)
	if err != nil || len(items) != 1 {
		t.Fatalf("inbox after three admissions of one run: %+v %v", items, err)
	}
}
