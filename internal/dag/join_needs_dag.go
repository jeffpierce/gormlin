package dag

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Everything below is state the DAG used to read straight out of other
// packages' ledger tables. Those tables are gone and the owners (conversation,
// providerhost, goal) are in other leaves, so each need is a compile-clean stub
// that fails at the point of cause naming what the join must supply.

func joinNeeds(what string) error {
	return fmt.Errorf("dag join needed: %s", what)
}

// joinChildResultIDs: the ids of the child results a work origin has produced,
// ascending by result sequence (was child_result_observations).
func (s *Store) joinChildResultIDs(_ context.Context, _ seam.WorkProducerIdentity, _ seam.OpaqueID) ([]seam.OpaqueID, error) {
	return nil, joinNeeds("conversation: child result ids of a work origin, in sequence order")
}

// joinOriginHasInvocation: whether the work origin ever accepted an invocation
// (was work_invocations).
func (s *Store) joinOriginHasInvocation(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinNeeds("conversation: whether a work origin has an accepted invocation")
}

// joinLatestPlanCommand: the command id of the origin's newest execution plan
// (was work_execution_plans).
func (s *Store) joinLatestPlanCommand(_ context.Context, _ seam.OpaqueID) (string, bool, error) {
	return "", false, joinNeeds("conversation: newest execution plan command id of a work origin")
}

// joinDecisionRecorded: whether a dispatch decision with this command id exists
// for the origin (was work_dispatch_decisions).
func (s *Store) joinDecisionRecorded(_ context.Context, _ seam.OpaqueID, _ string) (bool, error) {
	return false, joinNeeds("conversation: dispatch decision lookup for a work origin and command id")
}

// joinProviderAttemptState: the state of the provider attempt of an operation
// (was provider_attempts).
func (s *Store) joinProviderAttemptState(_ context.Context, _ seam.OpaqueID) (string, bool, error) {
	return "", false, joinNeeds("providerhost: provider attempt state of an operation")
}

// joinOperationHasReceipt: whether the operation reached a provider receipt
// (was receipts).
func (s *Store) joinOperationHasReceipt(_ context.Context, _ seam.OpaqueID) (bool, error) {
	return false, joinNeeds("providerhost: whether an operation has a provider receipt")
}

// joinOtherActiveDispatch: whether the conversation has an active dispatch other
// than operation (was dispatch_intents).
func (s *Store) joinOtherActiveDispatch(_ context.Context, _, _ seam.OpaqueID) (bool, error) {
	return false, joinNeeds("conversation: another active dispatch in a conversation")
}

// joinAcceptedDispatch: the accepted envelope and origin of an operation (was
// dispatch_intents accepted_json/origin_json).
func (s *Store) joinAcceptedDispatch(_ context.Context, _ seam.OpaqueID) (seam.Accepted, *seam.AcceptedOrigin, seam.SurfaceEndpoint, error) {
	return seam.Accepted{}, nil, seam.SurfaceEndpoint{}, joinNeeds("conversation: accepted envelope and origin of an operation")
}

// joinInvocationOperations: the operation ids of every accepted invocation of a
// work origin, first invocation then continuations in sequence order (was
// work_invocations and work_continuation_invocations).
func (s *Store) joinInvocationOperations(_ context.Context, _ seam.OpaqueID) ([]seam.OpaqueID, error) {
	return nil, joinNeeds("conversation: ordered operation ids of a work origin's invocation chain")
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
