package workexecution

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Only an admitted child origin can reach this provider-plan path. Parent
// results and other notifications are delivered by the shared inbox instead.
func (e *Executor) plan(ctx context.Context, producer *conversation.WorkProducer, enrollment seam.WorkExecutionEnrollment, snapshot seam.WorkExecutionSnapshot, revision uint64, next seam.NextTaskTurn) (*seam.WorkDispatchCommand, error) {
	if snapshot.Plan != nil && snapshot.Decision != nil && !safeRebase(snapshot.Decision) {
		if snapshot.Decision.Observation.Error != nil {
			return nil, *snapshot.Decision.Observation.Error
		}
		return nil, protocol("saved_plan_decision_held")
	}
	var previous seam.OpaqueID
	if snapshot.Plan != nil {
		previous = snapshot.Plan.CommandID
	}
	cmd, err := e.store.PrepareWorkExecutionPlan(ctx, producer, seam.WorkExecutionPlanRequest{
		WorkOriginID: enrollment.Command.WorkOriginID, ProducerRevision: enrollment.Command.ProducerRevision,
		PreviousCommandID: previous, Target: snapshot.CurrentTarget, ExpectedConfigRevision: revision, HostInput: next.Message, HostInputStays: next.Answers,
	})
	if err != nil {
		return nil, at("prepare_work_plan", err)
	}
	return &cmd, nil
}

func safeRebase(decision *seam.WorkAdmissionDecision) bool {
	if decision == nil || decision.Observation.Error == nil {
		return false
	}
	switch decision.Observation.Error.Code {
	case seam.CodeGenerationStale, seam.CodeConfigStale, seam.CodeConversationBusy:
		return true
	default:
		return false
	}
}
