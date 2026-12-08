package goalruntime

import (
	"context"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type GoalContinuationSelection func(context.Context, seam.GoalTarget) (seam.RouteModelCoordinate, uint64, error)

func (r *Runtime) admitContinuation(ctx context.Context, store terminalStore, producer *conversation.WorkProducer,
	goalID seam.OpaqueID, decision seam.GoalContinuationDecision, target seam.ConversationCoordinate,
	binding seam.WorkBindingIntent, route *seam.RouteModelCoordinate, configRevision uint64, parent *seam.OpaqueID) (seam.WakeAdmission, error) {
	message, err := r.store.ContinuationMessage(decision)
	if err != nil {
		return seam.WakeAdmission{}, err
	}
	wake := seam.WakeCreateCommand{InboxOrigin: "goal", InboxSourceRef: string(goalID), CommandID: decision.ContinuationCommand,
		ProducerRevision: 1, Source: target, Destination: target, Binding: binding, RouteModel: seam.CloneRouteModelCoordinate(route),
		ExpectedConfigRevision: configRevision, Input: seam.TextContent(message)}
	if parent != nil {
		origin := *parent
		wake.ParentWorkOriginID = &origin
	}
	admitted, err := store.AdmitWake(ctx, producer, wake, func(bindCtx context.Context, admitted seam.WakeAdmission) error {
		return r.store.BindGoalContinuationInbox(bindCtx, seam.GoalContinuationInboxBinding{GoalID: goalID,
			DecisionID: decision.DecisionID, InboxItemID: admitted.WorkOriginID})
	})
	if err == nil {
		slog.Default().Info("goal continuation message queued", "module", "goals", "receipt", true,
			"goal_id", goalID, "decision_id", decision.DecisionID, "receipt_id", admitted.ReceiptID,
			"inbox_item_id", admitted.WorkOriginID, "operation_id", admitted.OperationID,
			"message_goal_revision", decision.GoalRevision, "message_bytes", len(message))
	}
	return admitted, err
}
