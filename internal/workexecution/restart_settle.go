package workexecution

import (
	"context"
	"errors"
)

// settleChildrenAtStart settles, once, the children the previous process left
// unfinished (conversation.SettleChildrenAtStart): each is over, its results
// stay on it, and nothing is delivered to a parent, woken or retried. A child
// whose settlement could not be written is settled at the next start; this
// process never reads it again. It runs on its own goroutine so a large
// profile does not delay the reconcile loop.
func (e *Executor) settleChildrenAtStart() {
	defer close(e.restartDone)
	if _, err := e.store.SettleChildrenAtStart(e.ctx); err != nil && !errors.Is(err, context.Canceled) {
		e.log.Error("children of the previous run were not settled", "receipt", true, "cause", boundedError(err),
			"effect", "nothing of them is delivered or retried; the next start settles them")
	}
}
