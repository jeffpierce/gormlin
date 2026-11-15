package library

import "fmt"

// SessionRevision identifies acceptance order for queued browser snapshots.
type SessionRevision uint64

// SessionSaveObservation is a retained view of the latest queued snapshot.
// ObserveSessionSave never consumes or clears this state.
type SessionSaveObservation struct {
	State             string
	LatestRevision    SessionRevision
	PersistedRevision SessionRevision
	Error             error
	Retryable         bool
}

const (
	sessionSaveIdle        = "idle"
	sessionSavePending     = "pending"
	sessionSaveSaving      = "saving"
	sessionSaveSaved       = "saved"
	sessionSaveFailed      = "failed"
	sessionSaveUnavailable = "unavailable"
)

func unavailableSessionSave(latest SessionRevision, err error) SessionSaveObservation {
	if err == nil {
		err = fmt.Errorf("browser session persistence unavailable")
	}
	return SessionSaveObservation{State: sessionSaveUnavailable, LatestRevision: latest, Error: err}
}

// ObserveSessionSave returns one atomic retained state and the channel that
// closes on the next persistence-state change, including a recovered open.
func (s *Store) ObserveSessionSave() (SessionSaveObservation, <-chan struct{}) {
	if s == nil || s.mem == nil {
		return unavailableSessionSave(0, fmt.Errorf("browser library store unavailable")), nil
	}
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	if s.tabs == nil {
		o := unavailableSessionSave(s.mem.latestSessionRevision, s.tabPersistenceErr)
		o.Retryable = s.tabRootAvailable() && !s.tabOpening
		if s.tabOpening {
			o.State, o.Error = sessionSavePending, nil
		}
		return o, s.tabPersistenceChanged
	}
	return s.tabs.observe()
}

func (p *tabPersister) observe() (SessionSaveObservation, <-chan struct{}) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.observationLocked(), p.changed
}

func (p *tabPersister) observationLocked() SessionSaveObservation {
	state := sessionSaveIdle
	currentErr := p.lastErr
	if p.lastErrorRev != p.latestRevision {
		// Keep an older write failure for diagnostics, but do not project it as
		// an error for the newer current-intent snapshot.
		currentErr = nil
	}
	switch {
	case p.inFlight != 0 && p.inFlight == p.latestRevision:
		state = sessionSaveSaving
	case p.pending != nil:
		state = sessionSavePending
		if currentErr != nil && p.inFlight == 0 {
			state = sessionSaveFailed
		}
	case p.latestRevision > 0 && p.persistedRevision >= p.latestRevision:
		state = sessionSaveSaved
	case p.latestRevision > 0:
		state = sessionSavePending
	}
	return SessionSaveObservation{
		State: state, LatestRevision: p.latestRevision, PersistedRevision: p.persistedRevision,
		Error: currentErr, Retryable: state == sessionSaveFailed || (p.pending != nil && p.enabled && p.inFlight == 0),
	}
}
