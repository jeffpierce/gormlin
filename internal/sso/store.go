package sso

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// Section is the settings.json section API (settingsfile.File satisfies it).
type Section interface {
	Read(section string, v any) (bool, error)
	Write(section string, v any) error
}

// SectionName is the settings.json key this package owns.
const SectionName = "secure_browsing"

// Store publishes validated immutable snapshots. Refresh performs disk reads
// outside decision paths; invalid or unavailable settings publish a refusal.
type Store struct {
	sec      Section
	log      *slog.Logger
	mu       sync.Mutex
	snapshot atomic.Pointer[policySnapshot]
}

func NewStore(sec Section, log *slog.Logger) *Store {
	s := &Store{sec: sec, log: log}
	s.Refresh()
	return s
}

// Policy reads and validates the section. A missing section is the empty,
// unconfigured Policy.
func (s *Store) Policy() (Policy, error) {
	v := s.currentSnapshot()
	return v.policy, v.err
}

func (s *Store) load() (Policy, error) {
	v := s.readSnapshot()
	return v.policy, v.err
}

func (s *Store) readSnapshot() policySnapshot {
	var raw Settings
	if _, err := s.sec.Read(SectionName, &raw); err != nil {
		return policySnapshot{raw: raw, err: fmt.Errorf("read %s settings: %w", SectionName, err)}
	}
	p, err := ParseSettings(raw)
	if err != nil {
		return policySnapshot{raw: raw, err: fmt.Errorf("%s settings are invalid: %w", SectionName, err)}
	}
	return policySnapshot{policy: p, raw: raw}
}

// Save validates and writes settings in canonical form, returning the policy
// and the one it replaced (unconfigured when the old section was unreadable).
func (s *Store) Save(settings Settings) (saved, previous Policy, err error) {
	p, err := ParseSettings(settings)
	if err != nil {
		return Policy{}, Policy{}, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	previous, _ = s.load()
	if err := s.sec.Write(SectionName, p.Settings()); err != nil {
		return Policy{}, Policy{}, fmt.Errorf("write %s settings: %w", SectionName, err)
	}
	// Re-read the effective overlay, not the saved base: owner overrides win.
	v := s.readSnapshot()
	v.observed = time.Now()
	s.snapshot.Store(&v)
	return v.policy, previous, v.err
}

type policySnapshot struct {
	policy   Policy
	err      error
	raw      Settings
	observed time.Time
}

// Refresh serializes writers, never memory-only readers.
func (s *Store) Refresh() {
	s.mu.Lock()
	defer s.mu.Unlock()
	v := s.readSnapshot()
	v.observed = time.Now()
	s.snapshot.Store(&v)
}

// Watch follows hand edits to both settings files for this authority lifetime.
// Publication has no configuration revision of its own; the settings overlay
// remains authoritative, including invalid edits and recovery.
func (s *Store) Watch(ctx context.Context) {
	func() {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				s.Refresh()
			}
		}
	}()
}

// A stalled refresh cannot retain permissive policy indefinitely.
func (s *Store) currentSnapshot() policySnapshot {
	v := s.snapshot.Load()
	if v == nil {
		return policySnapshot{err: fmt.Errorf("secure policy snapshot unavailable")}
	}
	if time.Since(v.observed) > 3*time.Second {
		return policySnapshot{raw: v.raw, err: fmt.Errorf("secure policy refresh overdue")}
	}
	return *v
}
