package diag

import "time"

// FileSinkObservation captures one published generation and its current policy.
// EvidenceLoss describes known failed write attempts, not guessed missing bytes.
type FileSinkObservation struct {
	DesiredFormat, DesiredPath, Format, Path, ConsumerError string
	RuntimeError, EvidenceLoss                              string
	Budget                                                  int64
	MaxAge                                                  time.Duration
}

func (s *FileSinkSlot) Observe() FileSinkObservation {
	s.mu.RLock()
	active, retiring, prior := s.sink, s.retiring, s.flushErr
	state := FileSinkObservation{DesiredFormat: s.desiredF, DesiredPath: s.desiredP,
		Format: s.format, Path: s.path, ConsumerError: s.err, Budget: s.budget, MaxAge: s.maxAge}
	if active != nil {
		state.Budget, state.MaxAge = active.RetentionPolicy()
	}
	s.mu.RUnlock()
	if active != nil {
		if err := active.storedError(); err != nil {
			state.RuntimeError = err.Error()
		}
		if err := active.flushError(); err != nil {
			state.EvidenceLoss = err.Error()
		}
	}
	if retiring != nil {
		prior = firstError(prior, retiring.flushError())
	}
	if prior != nil {
		if state.EvidenceLoss != "" {
			state.EvidenceLoss += "; "
		}
		state.EvidenceLoss += "previous generation: " + prior.Error()
	}
	return state
}
