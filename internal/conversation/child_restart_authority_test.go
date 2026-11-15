package conversation

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRestartProducerRequiresBootCandidateAndExactAssignment(t *testing.T) {
	s, _, dispatch, _, _ := workStopFixture(t)
	origin := dispatch.command.WorkOriginID
	if _, err := s.OpenRestartedMessageProducer(context.Background(), ChildRestartCandidate{Origin: origin}); err == nil {
		t.Fatal("caller-supplied IDs minted a restart producer")
	}
	st, err := s.children()
	if err != nil {
		t.Fatal(err)
	}
	st.mu.Lock()
	st.bootOrigins[origin] = struct{}{}
	st.mu.Unlock()
	candidates, err := s.RestartChildCandidates()
	if err != nil {
		t.Fatal(err)
	}
	var candidate ChildRestartCandidate
	for _, entry := range candidates {
		if entry.Origin == origin {
			candidate = entry
			break
		}
	}
	producer, err := s.OpenRestartedMessageProducer(context.Background(), candidate)
	if err != nil {
		t.Fatalf("qualified boot candidate refused: %v", err)
	}
	tampered := candidate
	tampered.Origin = seam.NewOpaqueID()
	if _, err = s.OpenRestartedMessageProducer(context.Background(), tampered); err == nil {
		t.Fatal("changed candidate origin minted a producer")
	}
	st.mu.Lock()
	record := st.origins[origin]
	changed := record
	changed.Admission.Producer.PrincipalID = "other-principal"
	st.origins[origin] = changed
	st.mu.Unlock()
	if err = producer.validator(context.Background(), producer.identity, record.Admission.ProducerRevision); err == nil {
		t.Fatal("changed assignment producer remained authorized")
	}
	st.mu.Lock()
	st.origins[origin] = record
	st.mu.Unlock()
}
