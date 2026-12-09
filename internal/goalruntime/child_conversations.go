package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// HoldGoalChildConversation reports whether woken work queued in a goal's
// child conversation waits for the goal (goals/child_conversation.go).
func (r *Runtime) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	if err := r.recoverChildConversation(ctx, conversation); err != nil {
		return "", "", true, err
	}
	return r.store.HoldGoalChildConversation(ctx, conversation)
}
func (r *Runtime) OnGoalChildConversationsReleased(release func(seam.GoalChildRelease)) func() {
	return r.store.OnGoalChildConversationsReleased(release)
}
func (r *Runtime) RecordUnallocatedUsageAttempt(ctx context.Context, goal, attempt seam.OpaqueID, reason string) error {
	if err := r.store.RecordUnallocatedUsageAttempt(ctx, goal, attempt, reason); err != nil {
		return err
	}
	r.notifyAccountingChange(ctx, goal)
	return nil
}
func (r *Runtime) LinkGoalChildOriginToParentOperation(ctx context.Context, parent, origin seam.OpaqueID) (seam.GoalExecutionSnapshot, bool, error) {
	return r.store.LinkGoalChildOriginToParentOperation(ctx, parent, origin)
}

var _ seam.GoalAuthority = (*Runtime)(nil)
var _ seam.GoalExecutionSnapshotAuthority = (*Runtime)(nil)
var _ seam.GoalContinuationAuthority = (*Runtime)(nil)
var _ seam.GoalControlEventAuthority = (*Runtime)(nil)
var _ seam.GoalUsageMembershipWriter = (*Runtime)(nil)
var _ seam.GoalChildConversationHolds = (*Runtime)(nil)
var _ seam.GoalUsageUnallocatedWriter = (*Runtime)(nil)

func (r *Runtime) recoverChildConversation(ctx context.Context, conversation seam.OpaqueID) error {
	reader, ok := r.childAttributionReader.(interface {
		ReadGoalChildAdmissions(context.Context, seam.OpaqueID) ([]seam.ChildAdmission, error)
	})
	if !ok {
		return nil
	}
	admissions, err := reader.ReadGoalChildAdmissions(ctx, conversation)
	if err != nil {
		return err
	}
	unmatched, err := r.store.RecoverGoalChildConversations(conversation, admissions)
	if err != nil {
		return err
	}
	dag, ok := r.dagRunReader.(interface {
		ReadRetainedGoalChild(context.Context, seam.ChildAdmission) (seam.DAGGoalSource, bool, error)
	})
	if !ok {
		return nil
	}
	for _, admission := range unmatched {
		source, settled, err := dag.ReadRetainedGoalChild(ctx, admission)
		if err != nil {
			return err
		}
		if source.RunGoalID != "" {
			err = r.store.RecoverDAGChildConversation(ctx, conversation, source, settled)
			if err != nil {
				return err
			}
		}
	}
	return nil
}
