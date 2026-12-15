package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// steerPendingChildResults gives the child results waiting for a running
// native turn to that turn now, as one steer carrying their digest, through
// the same reservation and settlement as operator steer input. A batch the
// provider cannot take stays queued for turn end, and the log says why.
func (a *Authority) steerPendingChildResults(conversation, operation seam.OpaqueID, st *childSteerState) {
	stopped, stop := a.untilStopped()
	defer stop()
	ctx, cancel := context.WithTimeout(stopped, childSteerBudget)
	defer cancel()
	lister, listOK := a.store.(pendingInboxLister)
	store, steerOK := a.store.(inboxSteerStore)
	if !listOK || !steerOK || a.live == nil {
		return
	}
	pending, err := lister.ListPendingInboxForConversation(ctx, conversation, operation)
	if err != nil {
		a.log.Debug("message: child results wait for turn end", "module", "message", "conversation_id", conversation,
			"operation_id", operation, "boundary", "turn_end", "cause", typedCauseType(err))
		return
	}
	candidates := a.untriedChildResults(st, pending)
	if len(candidates) == 0 || a.runningTurnGoalHold(ctx, conversation, operation, "", "native_steer") != nil {
		return
	}
	waitTurnEnd := func(cause string, items []seam.InboxItem) {
		a.log.Info("message: child results wait for turn end", "module", "message", "conversation_id", conversation,
			"operation_id", operation, "boundary", "turn_end", "result_count", len(items), "cause", cause)
	}
	_, current, handle, err := a.snapshotLiveInvocation(ctx, operation)
	if err != nil || handle == nil || !current.Provider.CanSteer {
		// Not a refusal: the next inbox signal of this turn asks again.
		a.log.Debug("message: child results wait for turn end", "module", "message", "conversation_id", conversation,
			"operation_id", operation, "boundary", "turn_end", "result_count", len(candidates), "cause", "provider_cannot_steer_now")
		return
	}
	var prepared []seam.InboxItem
	for _, item := range candidates {
		ok, prepErr := store.PrepareInboxSteer(ctx, conversation, operation, item.ItemID)
		if prepErr == nil && ok {
			prepared = append(prepared, item)
		}
	}
	if len(prepared) == 0 {
		return
	}
	a.markChildResultsTried(st, prepared)
	settle := func(state seam.InboxState) {
		settleCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if finishErr := store.FinishInbox(settleCtx, inboxIDs(prepared), operation, state, ""); finishErr != nil {
			a.log.Error("message: child results sent into the running turn could not be settled", "receipt", true, "module", "message",
				"conversation_id", conversation, "operation_id", operation, "state", state, "cause", finishErr.Error(),
				"effect", "the queued rows for these results may be out of date")
		}
		if state == seam.InboxStatePending {
			a.mu.Lock()
			a.markInboxTurnWaitedLocked(conversation)
			a.mu.Unlock()
			a.scheduleInbox(conversation)
		}
	}
	// The provider sees what an ordinary turn would: the compact child view.
	text, ok := textOnly(childreport.CompactProviderView(seam.InboxContent(prepared)))
	if !ok || len(text) > seam.LiveControlMaxTextBytes {
		settle(seam.InboxStatePending)
		waitTurnEnd("not_steerable_text", prepared)
		return
	}
	native, applyErr := handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: seam.NewOpaqueID(), Expected: current.Provider,
		Action: seam.ProviderLiveSteer, Text: text}, func(before context.Context) error {
		return a.runningTurnGoalHold(before, conversation, operation, current.TraceID, "native_steer_before_issue")
	})
	// As for operator steer: text the provider may have taken is never left
	// queued, or it would arrive a second time at turn end.
	delivered := native.Acknowledged || (native.Issued && native.Reason != "steer_rejected")
	if !delivered {
		settle(seam.InboxStatePending)
		reason := native.Reason
		if _, state, held := seam.GoalNotActiveOf(applyErr); held {
			waitTurnEnd("goal_hold:"+string(state), prepared)
			return
		}
		if applyErr != nil && reason == "" {
			reason = applyErr.Error()
		}
		waitTurnEnd("provider_refused:"+reason, prepared)
		return
	}
	settle(seam.InboxStateDelivered)
	a.logChildResultDelivery(conversation, operation, "tool_boundary", prepared)
	a.logWith(operation, current.TraceID).Info("message: child results delivered into the running turn", "receipt", true,
		"module", "message", "route", "native_steer", "acknowledged", native.Acknowledged, "reason", native.Reason, "result_count", len(prepared))
}
