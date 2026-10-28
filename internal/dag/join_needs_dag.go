package dag

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// State the DAG reads from the conversation owner's in-process work registry,
// child state and dispatch journal (internal/conversation/work_join_reads.go).

func joinNeeds(what string) error {
	return fmt.Errorf("dag join needed: %s", what)
}

// joinChildResultIDs: the ids of the child results a work origin has produced,
// ascending by result sequence.
func (s *Store) joinChildResultIDs(_ context.Context, producer seam.WorkProducerIdentity, origin seam.OpaqueID) ([]seam.OpaqueID, error) {
	return s.conversations.WorkChildResultIDs(producer, origin)
}

// joinOriginHasInvocation: whether the work origin ever accepted an invocation.
func (s *Store) joinOriginHasInvocation(_ context.Context, origin seam.OpaqueID) (bool, error) {
	return s.conversations.WorkOriginHasInvocation(origin), nil
}

// joinLatestPlanCommand: the command id of the origin's newest execution plan.
func (s *Store) joinLatestPlanCommand(_ context.Context, origin seam.OpaqueID) (string, bool, error) {
	command, found := s.conversations.WorkLatestPlanCommand(origin)
	return command, found, nil
}

// joinDecisionRecorded: whether a dispatch decision with this command id exists
// for the origin.
func (s *Store) joinDecisionRecorded(_ context.Context, origin seam.OpaqueID, command string) (bool, error) {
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

// joinAcceptedDispatch: the accepted envelope, origin and endpoint of an operation.
func (s *Store) joinAcceptedDispatch(ctx context.Context, operation seam.OpaqueID) (seam.Accepted, *seam.AcceptedOrigin, seam.SurfaceEndpoint, error) {
	return s.conversations.AcceptedDispatchEvidence(ctx, operation)
}

// joinInvocationOperations: the operation ids of every accepted invocation of a
// work origin, first invocation then continuations in sequence order.
func (s *Store) joinInvocationOperations(_ context.Context, origin seam.OpaqueID) ([]seam.OpaqueID, error) {
	return s.conversations.WorkInvocationOperations(origin), nil
}

// goalSnapshot is the selected Goal snapshot of an accepted caller operation.
type goalSnapshot struct {
	OperationID, ConversationID, GoalID, WorkRole, ParentOperationID, WorkOriginID string
	GoalRevision                                                                   uint64
	StandingAgentID, PrincipalID                                                   string
	ParentGoalID, ParentPrincipalID, ParentStandingAgentID, ParentWorkRole         string
	ParentGoalRevision                                                             uint64
	LinkedChildOriginID                                                            string
}

// joinGoalSnapshots: Goal operation snapshots selected for a goal owner (was
// goal_operation_snapshots joined to goal_child_origins).
func (s *Store) joinGoalSnapshots(_ context.Context, _ seam.GoalDAGRunQuery) ([]goalSnapshot, error) {
	return nil, joinNeeds("goal: operation snapshots selected for a goal owner")
}
