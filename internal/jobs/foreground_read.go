package jobs

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// ReadForeground returns the exact waiter and terminal-result delivery for a
// foreground target. A background target deliberately returns nil,nil.
func (s *Store) ReadForeground(_ context.Context, target seam.JobTarget) (*seam.JobWaiter, *seam.JobResultOutboxRecord, error) {
	if err := validateTarget(target); err != nil {
		return nil, nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	b, err := s.loadRetained(target)
	if err != nil || b.Waiter == nil {
		return nil, nil, err
	}
	waiter := *b.Waiter
	var delivery *seam.JobResultOutboxRecord
	if id, ok := s.outboxByJob[target]; ok {
		copy := *s.outbox[id]
		delivery = &copy
	} else if b.Delivery != nil {
		copy := *b.Delivery
		delivery = &copy
	}
	return &waiter, delivery, nil
}
