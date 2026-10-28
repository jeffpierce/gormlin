package dag

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/goals"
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

// GoalSnapshotReader is the goal owner's in-process operation snapshots.
type GoalSnapshotReader interface {
	GoalDAGSnapshots(context.Context, seam.GoalDAGRunQuery) ([]goals.DAGSnapshot, error)
}

// SetGoalSnapshotReader connects the goal owner at composition.
func (s *Store) SetGoalSnapshotReader(r GoalSnapshotReader) {
	s.mu.Lock()
	s.goalSnapshots = r
	s.mu.Unlock()
}

// joinGoalSnapshots: Goal operation snapshots selected for a goal owner, with
// the goal's child-origin link and the parent operation's snapshot.
func (s *Store) joinGoalSnapshots(ctx context.Context, q seam.GoalDAGRunQuery) ([]goalSnapshot, error) {
	s.mu.Lock()
	reader := s.goalSnapshots
	s.mu.Unlock()
	if reader == nil {
		return nil, fmt.Errorf("dag: goal operation snapshots are not connected (SetGoalSnapshotReader)")
	}
	items, err := reader.GoalDAGSnapshots(ctx, q)
	if err != nil {
		return nil, err
	}
	out := make([]goalSnapshot, 0, len(items))
	for _, item := range items {
		g := item.Snapshot
		snap := goalSnapshot{OperationID: string(g.OperationID), ConversationID: string(g.ConversationID), GoalID: string(g.GoalID),
			WorkRole: g.WorkRole, ParentOperationID: string(g.ParentOperationID), WorkOriginID: string(g.WorkOriginID), GoalRevision: g.GoalRevision,
			StandingAgentID: string(g.StandingAgentID), PrincipalID: string(g.PrincipalID), LinkedChildOriginID: string(item.LinkedChildOriginID)}
		if p := item.Parent; p != nil {
			snap.ParentGoalID, snap.ParentPrincipalID, snap.ParentStandingAgentID = string(p.GoalID), string(p.PrincipalID), string(p.StandingAgentID)
			snap.ParentWorkRole, snap.ParentGoalRevision = p.WorkRole, p.GoalRevision
		}
		out = append(out, snap)
	}
	return out, nil
}
