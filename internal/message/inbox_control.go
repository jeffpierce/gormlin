package message

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptGuard is the store's answer to "may this actor interrupt that
// operation", asked before anything is written.
type interruptGuard interface {
	InterruptAllowed(context.Context, seam.LiveControlActor, seam.OpaqueID) (bool, error)
}

// controlInboxSteer delivers a steer. A graceful steer is a queue: it goes into
// the worker at once when it can, else waits for the next boundary. A forceful
// steer acts first: it cancels the operation, then queues its text, so the
// interrupt never waits behind the queue's durable write.
//
// A Jobs worker's steer goes to its task instead (inbox_task_steer.go).
func (a *Authority) controlInboxSteer(ctx context.Context, store seam.InboxControlStore, req seam.LiveControlBegin) (seam.LiveControlCommand, error) {
	started := time.Now()
	if tasks, ok := a.store.(taskSteerStore); ok {
		operation, isTask, err := tasks.TaskSteerTarget(ctx, req)
		if err != nil {
			return seam.LiveControlCommand{}, err
		}
		if isTask {
			req.Target.OperationID = operation
			if req.Mode == "forceful" {
				return a.interruptTaskTurn(ctx, store, tasks, req, started)
			}
		}
	}
	interruptedFirst := req.Mode == "forceful" && a.interruptFirst(ctx, store, req)
	if !interruptedFirst {
		if command, delivered := a.steerNow(ctx, req); delivered {
			return command, nil
		}
	}
	submitted, err := store.SubmitInboxControl(ctx, req)
	if err != nil {
		if interruptedFirst {
			a.logWith(req.Target.OperationID, "").Warn("forceful steer: the operation was interrupted but its text was not queued", "receipt", true,
				"control_command_id", req.CommandID, "cause", err.Error(), "elapsed_ms", time.Since(started).Milliseconds())
		}
		return submitted.Command, err
	}
	a.rememberInboxOwner(submitted.Owner)
	if req.Mode == "forceful" && submitted.Interrupt && !interruptedFirst {
		if _, err = a.Cancel(seam.WithCancelActor(ctx, liveControlActor(req.Actor), "inbox.forceful_steer"), req.Target.OperationID); err != nil {
			return submitted.Command, err
		}
	}
	a.scheduleInbox(submitted.Item.ConversationID)
	return submitted.Command, nil
}

// interruptFirst cancels the steered operation before its text is queued when
// the actor may interrupt it. It reports whether it did.
func (a *Authority) interruptFirst(ctx context.Context, store seam.InboxControlStore, req seam.LiveControlBegin) bool {
	guard, ok := store.(interruptGuard)
	if !ok {
		return false
	}
	log := a.logWith(req.Target.OperationID, "")
	allowed, err := guard.InterruptAllowed(ctx, req.Actor, req.Target.OperationID)
	if err != nil {
		log.Warn("forceful steer: interrupt authority unreadable; the steer is queued without interrupting first", "receipt", true,
			"control_command_id", req.CommandID, "cause", err.Error())
		return false
	}
	if !allowed {
		log.Info("forceful steer: this actor may not interrupt the operation; the steer is queued gracefully", "receipt", true,
			"control_command_id", req.CommandID)
		return false
	}
	started := time.Now()
	outcome, err := a.Cancel(seam.WithCancelActor(ctx, liveControlActor(req.Actor), "inbox.forceful_steer"), req.Target.OperationID)
	if err != nil {
		log.Warn("forceful steer: interrupt failed; the steer is queued without it", "receipt", true, "control_command_id", req.CommandID, "cause", err.Error())
		return false
	}
	log.Info("forceful steer: interrupted first", "receipt", true, "control_command_id", req.CommandID, "outcome", outcome, "elapsed_ms", time.Since(started).Milliseconds())
	return true
}
