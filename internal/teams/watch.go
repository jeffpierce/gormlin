package teams

import (
	"context"
	"time"
)

const (
	// watchInterval is how often a queued wake is read for completion.
	watchInterval = time.Second
	// watchBound is how long one delivery is watched. Past it the delivery
	// stays pending and is settled by the next Teams read or recover.
	watchBound = 30 * time.Minute
)

// watchDelivery settles one queued wake as soon as its work completes, so a
// member's reply lands in the channel when it is made, not when the operator
// next opens Teams. It ends when the delivery is terminal or the bound passes.
func (s *Store) watchDelivery(item PendingDelivery) {
	id := item.Delivery.DeliveryID
	ctx, cancel := context.WithTimeout(context.Background(), watchBound)
	defer cancel()
	ticker := time.NewTicker(watchInterval)
	defer ticker.Stop()
	s.log.Debug("teams.watch_started", "delivery_id", id, "agent_id", item.Delivery.TargetAgentID, "bound", watchBound.String())
	for {
		select {
		case <-ctx.Done():
			s.log.Warn("teams.watch_bound_reached", "delivery_id", id, "agent_id", item.Delivery.TargetAgentID, "bound", watchBound.String(), "cause", "watch time limit", "effect", "delivery no longer watched live")
			return
		case <-ticker.C:
		}
		current, open := s.openDelivery(id)
		if !open {
			s.log.Debug("teams.watch_ended", "delivery_id", id)
			return
		}
		if current.Delivery.WorkOriginID == "" {
			continue
		}
		if _, err := s.reconcileOne(ctx, current); err != nil {
			s.log.Debug("teams.watch_read_failed", "delivery_id", id, "cause", err.Error())
		}
	}
}

// openDelivery returns the delivery while it is not settled to a terminal state.
func (s *Store) openDelivery(id string) (PendingDelivery, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	rec, ok := s.dels[id]
	if !ok {
		return PendingDelivery{}, false
	}
	for _, d := range rec.ds {
		if d.DeliveryID == id && (d.State == DeliveryPending || d.State == DeliveryAccepted || d.State == DeliveryInterrupted || d.State == DeliveryHeld) {
			copied := *d
			copied.Target = s.targets[id]
			return PendingDelivery{Message: *rec.m, Delivery: copied}, true
		}
	}
	return PendingDelivery{}, false
}
