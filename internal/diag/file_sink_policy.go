package diag

import (
	"fmt"
	"time"
)

type retentionUpdate struct {
	budgetBytes int64
	maxAge      time.Duration
	done        chan error
}

func (s *FileSink) currentBudget() int64 {
	s.retentionMu.RLock()
	defer s.retentionMu.RUnlock()
	return s.budgetBytes
}

func (s *FileSink) currentMaxAge() time.Duration {
	s.retentionMu.RLock()
	defer s.retentionMu.RUnlock()
	return s.maxAge
}

// RetentionPolicy returns the live compressed-byte budget and segment age cap.
func (s *FileSink) RetentionPolicy() (int64, time.Duration) {
	return s.currentBudget(), s.currentMaxAge()
}

// UpdateRetention applies a new policy on the sink's single consumer goroutine
// and returns only after age and budget pruning have completed.
func (s *FileSink) UpdateRetention(budgetBytes int64, maxAge time.Duration) error {
	if budgetBytes <= 0 {
		return fmt.Errorf("diag: budgetBytes must be positive, got %d", budgetBytes)
	}
	if maxAge <= 0 {
		return fmt.Errorf("diag: maxAge must be positive, got %s", maxAge)
	}
	update := retentionUpdate{budgetBytes: budgetBytes, maxAge: maxAge, done: make(chan error, 1)}
	select {
	case s.policyUpdates <- update:
	case <-s.done:
		return errFileSinkClosed
	}
	select {
	case err := <-update.done:
		return err
	case <-s.done:
		return errFileSinkClosed
	}
}

func (s *FileSink) applyRetention(budgetBytes int64, maxAge time.Duration) error {
	s.retentionMu.Lock()
	s.budgetBytes = budgetBytes
	s.maxAge = maxAge
	s.retentionMu.Unlock()
	if err := s.pruneSegments(time.Now()); err != nil {
		s.noteError(fmt.Errorf("diag: apply updated retention: %w", err))
		return err
	}
	s.clearError()
	return nil
}
