package message

import (
	"context"
	"io"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/recoverypolicy"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// These controlled store reads protect the producer classification observed in
// ordinary packaged sends. They do not stand in for the packaged operator pass.
type recoveryInspectionStore struct {
	*fakeStore
	seam.RecoveryStore
	attempts     []seam.SavedProviderAttempt
	afterRead    func()
	observations []seam.OpaqueID
}

func (s *recoveryInspectionStore) LoadRecoveryAttempts(_ context.Context, conversationID, attemptID seam.OpaqueID) ([]seam.SavedProviderAttempt, error) {
	var result []seam.SavedProviderAttempt
	for _, attempt := range s.attempts {
		if attempt.ConversationID == conversationID && (attemptID == attempt.OperationID || (attemptID == "" && attempt.State == "pending")) {
			result = append(result, attempt)
		}
	}
	if s.afterRead != nil {
		hook := s.afterRead
		s.afterRead = nil
		hook()
	}
	return result, nil
}

func (s *recoveryInspectionStore) SaveRecoveryObservation(_ context.Context, _ seam.Conversation, operationID seam.OpaqueID, _ seam.RecoveryObservation, _ seam.RecoveryAttemptView) error {
	s.observations = append(s.observations, operationID)
	return nil
}

type recoveryInspectionClassifier struct{ seam.OutcomeClassifier }

func (recoveryInspectionClassifier) ClassifyRecovery(ctx context.Context, evidence seam.RecoveryEvidence) seam.RecoveryAttemptView {
	return recoverypolicy.Classify(ctx, evidence)
}

func newRecoveryInspectionFixture() (*Authority, *recoveryInspectionStore, seam.RecoveryInspectRequest) {
	c := seam.Conversation{ConversationID: "conversation", HeadID: "head", Generation: 1}
	store := &recoveryInspectionStore{fakeStore: newFakeStore()}
	store.seed(c)
	a := &Authority{store: store, classifier: recoveryInspectionClassifier{},
		inFlight: map[seam.OpaqueID]*opState{}, log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	return a, store, seam.RecoveryInspectRequest{ConversationID: c.ConversationID, ExpectedHeadID: c.HeadID, ExpectedGeneration: c.Generation}
}

func TestRecoveryInspectionSeparatesLiveOwnerFromUnownedPendingAttempt(t *testing.T) {
	a, store, request := newRecoveryInspectionFixture()
	store.attempts = []seam.SavedProviderAttempt{
		{OperationID: "live", ConversationID: request.ConversationID, State: "pending"},
		{OperationID: "unowned", ConversationID: request.ConversationID, State: "pending"},
	}
	a.inFlight["live"] = &opState{operationID: "live", conversationID: request.ConversationID, journalAdmitted: true, dispatchStarted: true}
	reply, err := a.InspectRecovery(context.Background(), request)
	if err != nil || len(reply.Attempts) != 1 || reply.Attempts[0].AttemptOperationID != "unowned" {
		t.Fatalf("exact live owner was not separated from unresolved work: %+v, %v", reply, err)
	}
	if len(store.observations) != 1 || store.observations[0] != "unowned" {
		t.Fatalf("live turn generated false durable recovery evidence: %+v", store.observations)
	}
	if reply.Attempts[0].RemoteState != "unavailable" {
		t.Fatalf("unknown remote outcome was hidden: %+v", reply.Attempts[0])
	}
	request.AttemptOperationID = "live"
	reply, err = a.InspectRecovery(context.Background(), request)
	if err != nil || len(reply.Attempts) != 0 {
		t.Fatalf("explicit inspection misclassified a live turn: %+v, %v", reply, err)
	}
}

func TestRecoveryInspectionRechecksPendingSnapshotAfterOwnerFinalizes(t *testing.T) {
	a, store, request := newRecoveryInspectionFixture()
	store.attempts = []seam.SavedProviderAttempt{{OperationID: "finishing", ConversationID: request.ConversationID, State: "pending"}}
	a.inFlight["finishing"] = &opState{operationID: "finishing", conversationID: request.ConversationID, journalAdmitted: true}
	store.afterRead = func() {
		// The first read captured pending, then the normal commit settled it
		// and finalization removed its exact live owner before classification.
		store.attempts[0].State = "completed"
		delete(a.inFlight, "finishing")
	}
	reply, err := a.InspectRecovery(context.Background(), request)
	if err != nil || len(reply.Attempts) != 0 || len(store.observations) != 0 {
		t.Fatalf("settled pending snapshot became false recovery: %+v observations=%+v err=%v", reply, store.observations, err)
	}
}

func TestRecoveryInspectionRetainsUnsettledAttemptAfterOwnerDisappears(t *testing.T) {
	a, store, request := newRecoveryInspectionFixture()
	store.attempts = []seam.SavedProviderAttempt{{OperationID: "lost-owner", ConversationID: request.ConversationID, State: "pending"}}
	a.inFlight["lost-owner"] = &opState{operationID: "lost-owner", conversationID: request.ConversationID, journalAdmitted: true}
	store.afterRead = func() { delete(a.inFlight, "lost-owner") }
	reply, err := a.InspectRecovery(context.Background(), request)
	if err != nil || len(reply.Attempts) != 1 || len(store.observations) != 1 || reply.Attempts[0].RemoteState != "unavailable" {
		t.Fatalf("genuinely unresolved attempt disappeared: %+v observations=%+v err=%v", reply, store.observations, err)
	}
}
