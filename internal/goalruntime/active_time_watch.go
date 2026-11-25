package goalruntime

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/statewatch"
)

// watchLocked starts the goal-write watcher while any span is open. Every
// change of a goal's state is a goal file write, so the watcher ends a span
// within moments of a pause, block, budget stop, completion or stop, whatever
// path made it. It exits when no span is open; the next span starts it again.
func (c *activeClock) watchLocked() {
	if c.watching || c.store == nil {
		return
	}
	c.watching = true
	go c.watch(c.store.Subscribe())
}

func (c *activeClock) watch(signal *statewatch.Signal) {
	defer signal.Close()
	for range signal.C() {
		c.mu.Lock()
		open := make([]seam.OpaqueID, 0, 2)
		for id, e := range c.goals {
			if e.open {
				open = append(open, id)
			}
		}
		if len(open) == 0 {
			c.watching = false
			c.mu.Unlock()
			return
		}
		c.mu.Unlock()
		for _, id := range open {
			state, err := c.store.GoalLifecycleState(context.Background(), id)
			if err != nil {
				c.observe(id, "unreadable", false, "goal_write_watcher: "+err.Error())
			} else if state != seam.GoalActive {
				c.observe(id, state, false, "goal_write_watcher")
			}
		}
	}
}
