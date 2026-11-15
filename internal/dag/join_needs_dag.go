package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// State the DAG reads from the conversation owner's in-process work registry,
// child state and dispatch journal (internal/conversation/work_join_reads.go).

// joinChildResultIDs: the ids of the child results a work origin has produced,
// ascending by result sequence.
func (s *Store) joinChildResultIDs(_ context.Context, producer seam.WorkProducerIdentity, origin seam.OpaqueID) ([]seam.OpaqueID, error) {
	return s.conversations.WorkChildResultIDs(producer, origin)
}

// joinOriginHasInvocation: whether the work origin ever accepted an invocation.
func (s *Store) joinOriginHasInvocation(_ context.Context, origin seam.OpaqueID) (bool, error) {
	return s.conversations.WorkInvocationPresence(origin)
}

// joinLatestPlanCommand: the command id of the origin's newest execution plan.
func (s *Store) joinLatestPlanCommand(_ context.Context, origin seam.OpaqueID) (string, bool, error) {
	command, found := s.conversations.WorkLatestPlanCommand(origin)
	return command, found, nil
}

// joinDecisionRecorded: whether a dispatch decision with this command id exists
// for the origin.
func (s *Store) joinDecisionRecorded(_ context.Context, origin seam.OpaqueID, command string) (bool, error) {
	if _, err := s.conversations.WorkInvocationPresence(origin); err != nil {
		return false, err
	}
	return s.conversations.WorkDecisionRecorded(origin, command), nil
}

// joinOperationHasReceipt: whether the operation reached its terminal result
// (the result frame that carries its receipt).
func (s *Store) joinOperationHasReceipt(_ context.Context, operation seam.OpaqueID) (bool, error) {
	return s.conversations.OperationHasResult(operation), nil
}

// joinOtherActiveDispatch: whether the conversation has an active dispatch other
// than operation.
func (s *Store) joinOtherActiveDispatch(_ context.Context, conversationID, operation seam.OpaqueID) (bool, error) {
	return s.conversations.OtherActiveDispatch(conversationID, operation), nil
}

// joinInvocationOperations: the operation ids of every accepted invocation of a
// work origin, first invocation then continuations in sequence order.
func (s *Store) joinInvocationOperations(_ context.Context, origin seam.OpaqueID) ([]seam.OpaqueID, error) {
	return s.conversations.WorkInvocationOperations(origin), nil
}
