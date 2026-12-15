package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenScopedChildMessageProducer keeps the original producer identity. A
// non-nil guard must be applied to the final inspection or control effect.
// The exact owner conversation gets no guard; the current successor
// destination of the child's saved owner is addressed by that saved owner.
func (s *Store) OpenScopedChildMessageProducer(ctx, lifetime context.Context, callerOperation, originID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, ChildControlGuard, error) {
	producer, owner, exactErr := s.OpenChildMessageProducer(ctx, lifetime, callerOperation, originID)
	if exactErr == nil {
		return producer, owner, nil, nil
	}
	caller, _, err := liveMessageCaller(ctx, callerOperation)
	if err != nil {
		return nil, owner, nil, err
	}
	if s.homes == nil || s.homes.Jobs == nil || !boundedIdentity(string(originID), 512) {
		return nil, owner, nil, exactErr
	}
	job, archived, err := s.homes.Jobs.ReadRetained(string(originID))
	if err != nil {
		return nil, owner, nil, fmt.Errorf("read retained child assignment: %w", err)
	}
	var record childOriginRecord
	if archived || job.Kind != childJobKind || json.Unmarshal(job.Body, &record) != nil {
		return nil, owner, nil, exactErr
	}
	owner = record.Admission.Producer
	if caller.ConversationID == owner.ConversationID {
		return nil, owner, nil, exactErr
	}
	scope, err := s.stageChildSuccessorScope(ctx, caller, owner)
	if err != nil {
		return nil, owner, nil, err
	}
	producer, err = s.openProducerForIdentity(lifetime, owner)
	if err != nil {
		return nil, owner, nil, err
	}
	scope.origin, scope.owner = originID, owner
	scope.admission, scope.command = record.Admission, record.Command
	return producer, owner, scope.guard, nil
}
