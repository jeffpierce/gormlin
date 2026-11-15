package conversation

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// OpenScopedChildMessageProducer keeps the original producer identity. A
// non-nil guard must be applied to the final inspection or control effect.
// Existing exact-parent callers retain the original unguarded capability.
func (s *Store) OpenScopedChildMessageProducer(ctx, lifetime context.Context, callerOperation, originID seam.OpaqueID) (*WorkProducer, seam.WorkProducerIdentity, ChildControlGuard, error) {
	producer, owner, exactErr := s.OpenChildMessageProducer(ctx, lifetime, callerOperation, originID)
	if exactErr == nil {
		return producer, owner, nil, nil
	}
	_, caller, _, err := s.openQualifiedChildCaller(ctx, lifetime, callerOperation)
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
	producer, owner, err = s.OpenChildMessageProducer(ctx, lifetime, record.Admission.Producer.ResourceID, originID)
	if err != nil {
		return nil, owner, nil, err
	}
	if caller.ConversationID == owner.ConversationID {
		return nil, owner, nil, exactErr
	}
	scope, err := s.stageChildSuccessorScope(ctx, caller, owner)
	if err != nil {
		return nil, owner, nil, err
	}
	scope.origin, scope.owner = originID, owner
	scope.admission, scope.command = record.Admission, record.Command
	return producer, owner, scope.guard, nil
}
