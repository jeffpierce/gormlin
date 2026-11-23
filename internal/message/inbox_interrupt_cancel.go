package message

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// interruptCancelGrace is how long an interrupt waits for its message to be
// recorded in memory before it cancels the running turn anyway.
//
// Why the cancel normally follows the in-memory record, by microseconds: when
// a cancelled goal turn ends, the goal runtime lists the pending inbox to tell
// "the operator replaced this turn" from "the operator stopped it" and blocks
// the goal on the second. The record must therefore exist when the turn ends.
// Recording it touches only memory, so the wait is not felt. If something
// holds it up (a lock, a successor lookup), the operator's press wins at this
// mark: the turn is cancelled, the goal may read it as a plain stop, and the
// log says so.
const interruptCancelGrace = 150 * time.Millisecond

// interruptCancel issues the cancel of one interrupt target exactly once, from
// whichever comes first: the caller's "message is queued in memory" point or
// the grace timer. It never waits on a durable write.
type interruptCancel struct {
	a            *Authority
	ctx          context.Context
	route        string
	conversation seam.OpaqueID
	item         seam.OpaqueID
	target       seam.OpaqueID
	arrivedAt    time.Time
	once         sync.Once
	timer        *time.Timer
	outcome      seam.CancelOutcome
	err          error
}

func (a *Authority) newInterruptCancel(ctx context.Context, route string, conversation, item, target seam.OpaqueID, arrivedAt time.Time) *interruptCancel {
	c := &interruptCancel{a: a, ctx: context.WithoutCancel(ctx), route: route, conversation: conversation, item: item, target: target, arrivedAt: arrivedAt}
	c.timer = time.AfterFunc(interruptCancelGrace, func() { c.fire("admission_slow") })
	return c
}

// release stops the grace timer once the caller is done with the interrupt.
func (c *interruptCancel) release() { c.timer.Stop() }

// fire cancels the target on the first call and returns that call's result on
// every later one. trigger says what released the cancel.
func (c *interruptCancel) fire(trigger string) (seam.CancelOutcome, error) {
	c.once.Do(func() {
		c.timer.Stop()
		c.outcome, c.err = c.a.Cancel(c.ctx, c.target)
		attrs := []any{"module", "message", "route", c.route, "conversation_id", c.conversation, "item_id", c.item,
			"target_operation_id", c.target, "trigger", trigger, "arrived_to_cancel_ms", time.Since(c.arrivedAt).Milliseconds(),
			"outcome", c.outcome}
		switch {
		case c.err != nil:
			c.a.log.Error("message: interrupt cancel failed", append(attrs, "cause", c.err.Error())...)
		case trigger == "admission_slow":
			c.a.log.Warn("message: interrupt cancel issued", append(attrs, "effect", "the turn was cancelled before the message was queued in memory; a goal may read this as a plain stop")...)
		default:
			c.a.log.Info("message: interrupt cancel issued", attrs...)
		}
	})
	return c.outcome, c.err
}
