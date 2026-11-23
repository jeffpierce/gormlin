package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// InterruptAllowed answers, without queueing anything, the question
// SubmitInboxControl answers when it queues a steer: may this actor interrupt
// the target operation? The person may; an agent may only for a child
// conversation. It lets a forceful steer cancel the operation first and queue
// its text afterwards, instead of waiting for the queue write before the
// cancel.
func (s *Store) InterruptAllowed(ctx context.Context, actor seam.LiveControlActor, operation seam.OpaqueID) (bool, error) {
	if err := authorizeLiveControlActor(ctx, actor); err != nil {
		return false, err
	}
	if actor.Endpoint != nil {
		return true, nil
	}
	accepted, _, err := readAcceptedDispatch(ctx, operation)
	if err != nil {
		return false, err
	}
	return childConversation(ctx, accepted.ConversationID)
}
