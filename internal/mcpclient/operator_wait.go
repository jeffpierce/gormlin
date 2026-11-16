package mcpclient

import (
	"context"
	"sync"
)

// callAsking keeps a tool call parked as waiting on the person while at least
// one of its server's questions is open, so the turn reads as waiting on the
// person exactly as for an agent's own question. The question is shown at once;
// the park itself may first wait for the operation's other running host calls
// to finish, as an agent's question does.
type callAsking struct {
	// mu is held across a park's end so a new park of the same call cannot
	// start while the previous one is resuming.
	mu     sync.Mutex
	open   int
	stop   context.CancelFunc
	parked chan func(context.Context) error
}

// beginAsking parks the call when its first question opens; the returned func
// ends this question and resumes the call when it was the last open one.
func (c *trackedCall) beginAsking() (end func()) {
	park := c.execution.ParkForOperator
	if park == nil || c.execution.ToolCallID == "" {
		return func() {}
	}
	c.asking.mu.Lock()
	c.asking.open++
	if c.asking.open == 1 {
		parkCtx, stop := context.WithCancel(c.ctx)
		parked := make(chan func(context.Context) error, 1)
		c.asking.stop, c.asking.parked = stop, parked
		go func() {
			resume, err := park(parkCtx, c.execution.ToolCallID)
			if err != nil {
				resume = nil
			}
			parked <- resume
		}()
	}
	c.asking.mu.Unlock()
	var once sync.Once
	return func() { once.Do(c.endAsking) }
}

func (c *trackedCall) endAsking() {
	c.asking.mu.Lock()
	defer c.asking.mu.Unlock()
	c.asking.open--
	if c.asking.open > 0 {
		return
	}
	c.asking.stop()
	if resume := <-c.asking.parked; resume != nil {
		_ = resume(context.WithoutCancel(c.ctx))
	}
	c.asking.stop, c.asking.parked = nil, nil
}
