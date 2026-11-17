package managedbroker

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (c *Coordinator) Retire(ctx context.Context, routeID seam.OpaqueID, generation int64) error {
	if c == nil || ctx == nil || routeID == "" || generation <= 0 {
		return failure("retire_identity_invalid")
	}
	r := route{routeID, generation}
	c.mu.Lock()
	c.retired[r] = true
	c.closeRetiredIdleLocked(r)
	c.signalLocked()
	for {
		pending := false
		for _, b := range c.brokers {
			if b.key.route != r {
				continue
			}
			if b.opening && b.spec.Kind == "dispatch" {
				pending = true
			}
			for p := range b.participants {
				if p.spec.Kind == "dispatch" && (!p.released || b.fences[p.thread]) {
					pending = true
				}
			}
			if b.closing {
				select {
				case <-b.done:
					if b.closeErr != nil {
						c.mu.Unlock()
						return b.closeErr
					}
				default:
					pending = true
				}
			}
		}
		if !pending {
			c.mu.Unlock()
			return nil
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return failure("retirement_cleanup_unconfirmed")
		case <-changed:
		}
		c.mu.Lock()
	}
}

// Close joins every retained broker and its accepted accounting worker. A
// caller timeout stops only observation; a completed cleanup error stays held.
func (c *Coordinator) Close(ctx context.Context) error {
	if c == nil {
		return nil
	}
	if ctx == nil {
		return failure("close_context_invalid")
	}
	c.mu.Lock()
	c.closed = true
	for _, b := range c.brokers {
		if b.opening {
			b.startupCancel()
		}
		for p := range b.participants {
			if !p.released {
				go p.Close()
			}
		}
		b.closeIfUnusedLocked()
	}
	c.signalLocked()
	for {
		var pending <-chan struct{}
		var result error
		for _, b := range c.brokers {
			select {
			case <-b.done:
				result = errors.Join(result, b.closeErr)
				// The bounded accounting phase can finish with an error while
				// its callback still owns a store. Join that same worker too.
				if b.lateDone != nil {
					select {
					case <-b.lateDone:
					default:
						pending = b.lateDone
					}
				}
			default:
				pending = b.done
			}
		}
		if pending == nil {
			c.mu.Unlock()
			return result
		}
		changed := c.changed
		c.mu.Unlock()
		select {
		case <-ctx.Done():
			return errors.Join(result, failure("shutdown_cleanup_unconfirmed"))
		case <-pending:
		case <-changed:
		}
		c.mu.Lock()
	}
}
