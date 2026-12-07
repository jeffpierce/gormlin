package library

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/layoutfile"
)

func (s *Store) tabRootAvailable() bool {
	return s != nil && s.homes != nil && s.homes.Files != nil && s.homes.Files.Root() != ""
}

// Caller holds mem.mu. An unavailable observer must wake when an explicit
// retry opens the same authority, not remain parked forever on a nil channel.
func (s *Store) tabChangedLocked() {
	if s.tabPersistenceChanged != nil {
		close(s.tabPersistenceChanged)
	}
	s.tabPersistenceChanged = make(chan struct{})
}

func (s *Store) sessionPersister() (*tabPersister, error) {
	if s == nil || s.mem == nil {
		return nil, fmt.Errorf("browser session persistence unavailable")
	}
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	if s.tabs != nil {
		return s.tabs, nil
	}
	if s.tabOpening {
		return nil, fmt.Errorf("browser session persistence open is pending")
	}
	if s.tabPersistenceErr != nil {
		return nil, s.tabPersistenceErr
	}
	return nil, fmt.Errorf("browser session persistence unavailable")
}

func (s *Store) retryTabPersister() (*tabPersister, error) {
	if s == nil || s.mem == nil || !s.tabRootAvailable() {
		return nil, fmt.Errorf("browser session persistence has no file authority")
	}
	// An open attempt may do IO, but it holds no session memory/state mutex.
	// QueueSession remains able to retain a newer snapshot while it runs.
	s.tabOpenMu.Lock()
	defer s.tabOpenMu.Unlock()
	s.mem.mu.Lock()
	if s.tabs != nil {
		p := s.tabs
		s.mem.mu.Unlock()
		return p, nil
	}
	s.tabOpening = true
	s.tabChangedLocked()
	s.mem.mu.Unlock()
	p, err := newTabPersister(s.homes.Files.Root())
	s.mem.mu.Lock()
	s.tabOpening = false
	if err != nil {
		s.tabPersistenceErr = fmt.Errorf("browser session persistence unavailable: %w", err)
		s.tabChangedLocked()
		s.mem.mu.Unlock()
		return nil, err
	}
	s.tabs, s.tabPersistenceErr = p, nil
	s.tabsLoaded = true // current live intent stays authoritative; never reload old tabs on retry
	p.enabled = s.tabPersistenceEnabled
	start := p.enabled
	p.workerStarted = start
	var omitted []sessionOmission
	if s.mem.latestSessionRevision > 0 {
		var image layoutfile.Layout
		image, omitted = s.mem.sessionImageLocked()
		p.queueSession(s.mem.latestSessionRevision, image)
	}
	s.tabChangedLocked()
	s.mem.mu.Unlock()
	logSessionOmissions(omitted)
	if start {
		go p.writeLoop()
	}
	return p, nil
}
