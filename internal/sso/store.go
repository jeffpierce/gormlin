package sso

import (
	"fmt"
	"log/slog"
	"sync"
)

// Section is the settings.json section API (settingsfile.File satisfies it).
type Section interface {
	Read(section string, v any) (bool, error)
	Write(section string, v any) error
}

// SectionName is the settings.json key this package owns.
const SectionName = "secure_browsing"

// Store keeps the secure_browsing section. Every read parses it at the
// boundary, so a hand edit to settings.json or gormlin.json applies at the next
// decision and an invalid edit is refused with its cause, never half-used.
type Store struct {
	sec Section
	log *slog.Logger
	mu  sync.Mutex
}

func NewStore(sec Section, log *slog.Logger) *Store {
	return &Store{sec: sec, log: log}
}

// Policy reads and validates the section. A missing section is the empty,
// unconfigured Policy.
func (s *Store) Policy() (Policy, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.load()
}

func (s *Store) load() (Policy, error) {
	var raw Settings
	if _, err := s.sec.Read(SectionName, &raw); err != nil {
		return Policy{}, fmt.Errorf("read %s settings: %w", SectionName, err)
	}
	p, err := ParseSettings(raw)
	if err != nil {
		return Policy{}, fmt.Errorf("%s settings are invalid: %w", SectionName, err)
	}
	return p, nil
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
	return p, previous, nil
}
