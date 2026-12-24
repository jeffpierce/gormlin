package message

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A provider that refuses the request carrying a job result does not cost Prime
// the result: it waits, starts no turn by itself, and is in the next request.
func TestJobResultInARefusedRequestGoesWithTheNextOne(t *testing.T) {
	var item seam.OpaqueID
	r := newPrimeInbox(t, nil, func(r *primeInbox, call int32, req seam.DispatchRequest) (seam.DispatchOutcome, error) {
		switch call {
		case 1:
			item = r.finishJob("the build passed")
			return clockRound(), nil
		case 2:
			started := true
			refused := seam.TypedError{Code: seam.CodeProviderRejected, Phase: seam.PhaseProvider, Message: "refused",
				UnderlyingCause: seam.UnderlyingCause{Source: "anthropic.messages", Type: "authentication_error", ProviderStatus: "401"}}
			return seam.DispatchOutcome{Started: &started, Failure: &refused}, refused
		case 3:
			if now, history := carried(r.t, req, "the build passed"); now != 1 || history != 0 {
				r.t.Errorf("the next request carries the job result %d times and its history %d times, want 1 and 0", now, history)
			}
		}
		return endOfTurn(), nil
	})
	r.send("work on it")
	r.turnEnds("the refused turn")
	if got, ok := r.store.ReadInboxItem(item); !ok || got.State != seam.InboxStatePending {
		t.Fatalf("the refused job result is %s (%s), want pending", got.State, got.Cause)
	}
	r.a.startInboxTurn(r.coord)
	if op := r.a.conversationOperation(r.prime.ConversationID); op != "" || r.calls.Load() != 2 {
		t.Fatalf("the waiting job result started a turn against the provider that refused it (%s)", op)
	}
	r.send("try again")
	r.turnEnds("the next turn")
	r.a.Close()
	if got, _ := r.store.ReadInboxItem(item); got.State != seam.InboxStateDelivered || r.calls.Load() != 3 {
		t.Fatalf("the job result is %s after %d requests, want delivered after 3", got.State, r.calls.Load())
	}
}

// boundaryStopStore presses Stop right after the tool boundary claimed input.
type boundaryStopStore struct {
	*conversation.Store
	stop func(seam.OpaqueID)
}

func (s boundaryStopStore) PrepareInboxTurn(ctx context.Context, target seam.LiveControlTarget, revision uint64) (seam.InboxBatch, error) {
	batch, err := s.Store.PrepareInboxTurn(ctx, target, revision)
	if len(batch.Items) != 0 {
		s.stop(target.OperationID)
	}
	return batch, err
}

// A Stop, or a steer that cuts the turn, between the claim and the request that
// would have carried it puts the job result back; the next turn has it, once.
func TestStopAfterTheBoundaryPutsTheJobResultBack(t *testing.T) {
	for name, cause := range map[string]CancellationCause{"stop": CancellationCauseOperatorStop, "steer": cancellationCauseSteer} {
		t.Run(name, func(t *testing.T) { cutAfterTheBoundary(t, cause) })
	}
}

func cutAfterTheBoundary(t *testing.T, cause CancellationCause) {
	var item seam.OpaqueID
	r := newPrimeInbox(t, func(r *primeInbox) boundaryStopStore {
		return boundaryStopStore{Store: r.store, stop: func(op seam.OpaqueID) {
			if _, err := r.a.CancelWithCause(context.Background(), op, cause); err != nil {
				r.t.Error(err)
			}
		}}
	}, func(r *primeInbox, call int32, req seam.DispatchRequest) (seam.DispatchOutcome, error) {
		if call == 1 {
			item = r.finishJob("the build passed")
			return clockRound(), nil
		}
		if now, history := carried(r.t, req, "the build passed"); now != 1 || history != 0 {
			r.t.Errorf("the next request carries the job result %d times and its history %d times, want 1 and 0", now, history)
		}
		return endOfTurn(), nil
	})
	r.send("work on it")
	r.turnEnds("the stopped turn")
	r.turnEnds("the next turn")
	r.a.Close()
	if got, _ := r.store.ReadInboxItem(item); got.State != seam.InboxStateDelivered || r.calls.Load() != 2 {
		t.Fatalf("the job result is %s (%s) after %d requests, want delivered after 2", got.State, got.Cause, r.calls.Load())
	}
}
