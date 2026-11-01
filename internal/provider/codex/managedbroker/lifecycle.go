package managedbroker

import (
	"context"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (c *Coordinator) Retire(ctx context.Context, routeID seam.OpaqueID, generation int64) error {
	if c == nil || ctx == nil || routeID == "" || generation <= 0 {
		return failure("retire_identity_invalid")
	}
	r := route{routeID, generation}
	c.mu.Lock()
	c.retired[r] = true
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
		pending := false
		for _, b := range c.brokers {
			if b.closeErr != nil {
				c.mu.Unlock()
				return b.closeErr
			}
			select {
			case <-b.done:
			default:
				pending = true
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
			return failure("shutdown_cleanup_unconfirmed")
		case <-changed:
		}
		c.mu.Lock()
	}
}
