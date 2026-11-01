package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// lastOperationID is the operation of the newest result or assistant line in
// a conversation's transcript file: the run that produced its latest answer.
func (f *TranscriptFiles) lastOperationID(ctx context.Context, conversationID string) (string, error) {
	if err := ctx.Err(); err != nil {
		return "", err
	}
	f.mu.Lock()
	defer f.mu.Unlock()
	state, _, _, err := f.state(conversationID)
	if err != nil {
		return "", err
	}
	var op string
	for _, line := range state.ordered {
		if line.OperationID != "" && (line.Kind == "result" || line.Message != nil && line.Message.Role == "assistant") {
			op = line.OperationID
		}
	}
	return op, nil
}

// readGoalChildAttributionDurable proves a child's attribution source for a
// parent operation that ended with an earlier process. The child admission in
// jobs/<origin>.json names the producer (parent operation, principal,
// standing agent, conversation), the parent work origin and the child
// conversation; the child's operation is read from that conversation's
// transcript file. Nothing here needs the in-process dispatch or enrollment.
func (s *Store) readGoalChildAttributionDurable(ctx context.Context, parentOperation, childOrigin seam.OpaqueID) (seam.GoalChildWorkSource, error) {
	var out seam.GoalChildWorkSource
	rec, ok, err := s.childOrigin(childOrigin)
	if err != nil {
		return out, err
	}
	adm := rec.Admission
	if !ok || adm.WorkOriginID != childOrigin || adm.Producer.Kind != MessageWorkProducerKind || adm.Producer.ResourceID != parentOperation ||
		adm.Child.ConversationID == "" {
		return out, producerUnavailable("goal_child_admission_lineage")
	}
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return out, err
	}
	op, err := files.lastOperationID(ctx, string(adm.Child.ConversationID))
	if err != nil {
		return out, err
	}
	if op == "" {
		return out, producerUnavailable("goal_child_operation_not_retained")
	}
	parentOrigin := seam.OpaqueID("")
	if adm.ParentWorkOriginID != nil {
		parentOrigin = *adm.ParentWorkOriginID
	}
	s.log.Info("conversation.goal.child_source_from_files", "module", "conversation", "work_origin_id", childOrigin,
		"parent_operation_id", parentOperation, "operation_id", op)
	return seam.GoalChildWorkSource{WorkOriginID: childOrigin, ParentOperationID: parentOperation, ParentWorkOriginID: parentOrigin,
		OperationID: seam.OpaqueID(op), PrincipalID: adm.Producer.PrincipalID, ProducerStandingAgentID: adm.Producer.StandingAgentID,
		ConversationID: adm.Child.ConversationID, Target: adm.Child, OriginKind: "child"}, nil
}
