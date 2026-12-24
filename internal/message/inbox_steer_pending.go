package message

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/childreport"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// steerPendingInbox gives everything waiting for a running native turn to that
// turn now, as one steer, through the same reservation and settlement as
// operator steer input. What a steer cannot carry (an image, or text past its
// size) and a batch the provider cannot take stay queued for turn end, and the
// log says why.
func (a *Authority) steerPendingInbox(conversation, operation seam.OpaqueID, st *inboxSteerState) {
	stopped, stop := a.untilStopped()
	defer stop()
	ctx, cancel := context.WithTimeout(stopped, inboxSteerBudget)
	defer cancel()
	inbox, inboxOK := a.store.(seam.InboxStore)
	store, steerOK := a.store.(inboxSteerStore)
	if !inboxOK || !steerOK || a.live == nil {
		return
	}
	waitTurnEnd := func(level slog.Level, cause string, count int) {
		a.log.Log(ctx, level, "message: inbox waits for turn end", "module", "message", "conversation_id", conversation,
			"operation_id", operation, "boundary", "turn_end", "item_count", count, "cause", cause)
	}
	pending, err := inbox.PrepareInboxStart(ctx, conversation)
	if err != nil {
		waitTurnEnd(slog.LevelDebug, typedCauseType(err), 0)
		return
	}
	var candidates []seam.InboxItem
	untried := a.untriedInbox(st, pending)
	for _, item := range untried {
		if _, ok := steerText(append(candidates, item)); ok {
			candidates = append(candidates, item)
		}
	}
	if left := len(untried) - len(candidates); left > 0 {
		waitTurnEnd(slog.LevelDebug, "not_steerable_text", left)
	}
	if len(candidates) == 0 || a.runningTurnGoalHold(ctx, conversation, operation, "", "native_steer") != nil {
		return
	}
	_, current, handle, err := a.snapshotLiveInvocation(ctx, operation)
	if err != nil || handle == nil || !current.Provider.CanSteer {
		// Not a refusal: the next inbox signal of this turn asks again.
		waitTurnEnd(slog.LevelDebug, "provider_cannot_steer_now", len(candidates))
		return
	}
	var prepared []seam.InboxItem
	for _, item := range candidates {
		claimed, ok, prepErr := store.PrepareInboxSteer(ctx, conversation, operation, item.ItemID)
		if prepErr == nil && ok {
			prepared = append(prepared, claimed)
		}
	}
	if len(prepared) == 0 {
		return
	}
	a.markInboxTried(st, prepared)
	settle := func(state seam.InboxState) {
		settleCtx, done := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
		defer done()
		if finishErr := store.FinishInbox(settleCtx, inboxIDs(prepared), operation, state, ""); finishErr != nil {
			a.log.Error("message: inbox sent into the running turn could not be settled", "receipt", true, "module", "message",
				"conversation_id", conversation, "operation_id", operation, "state", state, "cause", finishErr.Error(),
				"effect", "the queued rows for these items may be out of date")
		}
		if state == seam.InboxStatePending {
			a.mu.Lock()
			a.markInboxTurnWaitedLocked(conversation)
			a.mu.Unlock()
			a.scheduleInbox(conversation)
		}
	}
	// Built from the claimed items: the person may have edited one since the read above.
	text, ok := steerText(prepared)
	if !ok {
		settle(seam.InboxStatePending)
		waitTurnEnd(slog.LevelInfo, "edited_not_steerable", len(prepared))
		return
	}
	native, applyErr := handle.Apply(ctx, seam.ProviderLiveCommand{CommandID: seam.NewOpaqueID(), Expected: current.Provider,
		Action: seam.ProviderLiveSteer, Text: text}, func(before context.Context) error {
		if held := a.runningTurnGoalHold(before, conversation, operation, current.TraceID, "native_steer_before_issue"); held != nil {
			return held
		}
		// Adopted before the text goes out: once the provider has it, the turn
		// can end before this goroutine runs again, and its end must find the
		// goal whose wake it took. If the steer is refused, the wake is still
		// queued and starts the goal's next turn. A failure is logged there.
		_, _ = a.adoptDeliveredGoals(before, conversation, operation, inboxIDs(prepared))
		return nil
	})
	// As for operator steer: text the provider may have taken is never left
	// queued, or it would arrive a second time at turn end.
	delivered := native.Acknowledged || (native.Issued && native.Reason != "steer_rejected")
	if !delivered {
		settle(seam.InboxStatePending)
		reason := native.Reason
		if _, state, held := seam.GoalNotActiveOf(applyErr); held {
			waitTurnEnd(slog.LevelInfo, "goal_hold:"+string(state), len(prepared))
			return
		}
		if applyErr != nil && reason == "" {
			reason = applyErr.Error()
		}
		waitTurnEnd(slog.LevelInfo, "provider_refused:"+reason, len(prepared))
		return
	}
	settle(seam.InboxStateDelivered)
	a.logChildResultDelivery(conversation, operation, "tool_boundary", prepared)
	a.logWith(operation, current.TraceID).Info("message: inbox delivered into the running turn", "receipt", true,
		"module", "message", "route", "native_steer", "acknowledged", native.Acknowledged, "reason", native.Reason, "item_count", len(prepared), "item_ids", inboxIDs(prepared))
}

// steerText is a batch as one steer: what an ordinary turn would show, with the
// compact child view. ok is false when a steer cannot carry it.
func steerText(items []seam.InboxItem) (string, bool) {
	return steerableText(childreport.CompactProviderView(seam.InboxContent(items)))
}
