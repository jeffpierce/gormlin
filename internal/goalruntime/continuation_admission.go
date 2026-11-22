package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type GoalContinuationSelection func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error)

func (r *Runtime) admitContinuation(ctx context.Context, store terminalStore, producer *conversation.WorkProducer,
	goalID seam.OpaqueID, decision seam.GoalContinuationDecision, target seam.ConversationCoordinate,
	binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate, configRevision uint64, parent *seam.OpaqueID) (seam.WakeAdmission, error) {
	wake := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: string(goalID), CommandID: decision.ContinuationCommand,
		ProducerRevision: 1, Source: target, Destination: target, Binding: binding, RouteModel: seam.CloneRouteModelCoordinate(route),
		ExpectedConfigRevision: configRevision, Input: goalContinuationInput()}
	if decision.Reason == seam.GoalBoundaryReasonCheckIn {
		wake.Input = goalCheckInInput()
	}
	if decision.Reason == seam.GoalBoundaryReasonHostRestart {
		wake.Input = goalHostRestartInput()
	}
	if decision.Reason == seam.GoalBoundaryReasonCrashRestart {
		wake.Input = seam.TextContent(seam.GoalCrashRestartInput)
	}
	if parent != nil {
		origin := *parent
		wake.ParentWorkOriginID = &origin
	}
	return store.AdmitWake(ctx, producer, wake, func(bindCtx context.Context, admitted seam.WakeAdmission) error {
		return r.store.BindGoalContinuationInbox(bindCtx, seam.GoalContinuationInboxBinding{GoalID: goalID,
			DecisionID: decision.DecisionID, InboxItemID: admitted.WorkOriginID})
	})
}
