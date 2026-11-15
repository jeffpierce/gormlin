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
	s.retentionMu.RLock()
	defer s.retentionMu.RUnlock()
	return s.budgetBytes, s.maxAge
}

// UpdateRetention applies a new policy on the sink's single consumer goroutine
// and waits at most two seconds. Success confirms pruning completed. A timeout
// does not cancel an already admitted filesystem operation; RetentionPolicy
// remains the authority for its observed policy.
func (s *FileSink) UpdateRetention(budgetBytes int64, maxAge time.Duration) error {
	if budgetBytes <= 0 {
		return fmt.Errorf("diag: budgetBytes must be positive, got %d", budgetBytes)
	}
	if maxAge <= 0 {
		return fmt.Errorf("diag: maxAge must be positive, got %s", maxAge)
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	update := retentionUpdate{budgetBytes: budgetBytes, maxAge: maxAge, done: make(chan error, 1)}
	select {
	case s.policyUpdates <- update:
	case <-s.done:
		return errFileSinkClosed
	case <-timer.C:
		return fmt.Errorf("diag: retention update timed out; inspect observed policy before retry")
	}
	select {
	case err := <-update.done:
		return err
	case <-s.done:
		return errFileSinkClosed
	case <-timer.C:
		return fmt.Errorf("diag: retention update timed out; inspect observed policy before retry")
	}
}

func (s *FileSink) applyRetention(budgetBytes int64, maxAge time.Duration) error {
	s.retentionMu.Lock()
	s.budgetBytes = budgetBytes
	s.maxAge = maxAge
	s.retentionMu.Unlock()
	if err := s.pruneSegments(time.Now()); err != nil {
		s.setOperationError("retention", fmt.Errorf("diag: apply updated retention: %w", err))
		return err
	}
	s.setOperationError("retention", nil)
	if err := s.ensureActive(true); err != nil {
		return err
	}
	s.reportReopen()
	return nil
}
