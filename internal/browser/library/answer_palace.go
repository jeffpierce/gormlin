package library

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	answerPalaceStateUnsaved     = "unsaved"
	answerPalaceStatePending     = "pending"
	answerPalaceStateSaved       = "saved"
	answerPalaceStateFailed      = "failed"
	answerPalaceStateUnavailable = "unavailable"
)

type answerPalaceError struct {
	Stage string
	Cause error
}

func (e *answerPalaceError) Error() string {
	return fmt.Sprintf("browser answer palace %s: %v", e.Stage, e.Cause)
}
func (e *answerPalaceError) Unwrap() error { return e.Cause }

type answerPalaceRow struct {
	save seam.BrowserAnswerPalaceSave
}

func palaceKey(principalID, answerID string) string { return principalID + "|" + answerID }

// LoadAnswerPalace returns nil,nil when no in-process intent exists for this
// principal. It never reads or reconstructs the answer body.
func (s *Store) LoadAnswerPalace(_ context.Context, principalID, answerID string) (*seam.BrowserAnswerPalaceSave, error) {
	if principalID == "" || answerID == "" {
		return nil, fmt.Errorf("browser answer palace: principal and answer are required")
	}
	if err := s.usable("browser answer palace"); err != nil {
		return nil, err
	}
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	row := s.mem.palace[palaceKey(principalID, answerID)]
	if row == nil {
		return nil, nil
	}
	save := row.save
	return &save, nil
}

// PrepareAnswerPalace records the pending destination before any Palace call.
// An existing identity keeps its original destination.
func (s *Store) PrepareAnswerPalace(_ context.Context, candidate seam.BrowserAnswerPalaceSave) (seam.BrowserAnswerPalaceSave, error) {
	if err := validateAnswerPalace(candidate, false); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	if err := s.usable("browser answer palace"); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	m := s.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := palaceKey(candidate.Source.PrincipalID, candidate.AnswerID)
	if existing := m.palace[key]; existing != nil {
		if !sameAnswerIdentity(existing.save, candidate) {
			return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: answer identity conflict")
		}
		if existing.save.State == answerPalaceStateSaved {
			return existing.save, nil
		}
		candidate = existing.save
	} else {
		for _, other := range m.palace {
			if other.save.SourceKey == candidate.SourceKey {
				return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: source identity already belongs to answer %q", other.save.AnswerID)
			}
		}
	}
	candidate.State = answerPalaceStatePending
	candidate.ErrorCode, candidate.Error, candidate.Receipt = "", "", nil
	m.palace[key] = &answerPalaceRow{save: candidate}
	slog.Default().Debug("browser answer palace intent pending", "module", "browser", "answer_id", candidate.AnswerID, "database", candidate.Database)
	return candidate, nil
}

// SettleAnswerPalace stores the observed Palace outcome. A saved row is
// monotonic against late failed or uncertain replies.
func (s *Store) SettleAnswerPalace(_ context.Context, candidate seam.BrowserAnswerPalaceSave) (seam.BrowserAnswerPalaceSave, error) {
	if err := validateAnswerPalace(candidate, true); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	if err := s.usable("browser answer palace"); err != nil {
		return seam.BrowserAnswerPalaceSave{}, err
	}
	m := s.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	key := palaceKey(candidate.Source.PrincipalID, candidate.AnswerID)
	existing := m.palace[key]
	if existing == nil {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: pending intent is missing")
	}
	if !sameAnswerIdentity(existing.save, candidate) || existing.save.Database != candidate.Database {
		return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: immutable intent conflict")
	}
	if existing.save.State == answerPalaceStateSaved {
		if candidate.State != answerPalaceStateSaved {
			return existing.save, nil
		}
		if !sameSavedProof(existing.save, candidate) {
			return seam.BrowserAnswerPalaceSave{}, fmt.Errorf("browser answer palace: conflicting saved Palace receipt")
		}
		return candidate, nil
	}
	existing.save = candidate
	slog.Default().Debug("browser answer palace intent settled", "module", "browser", "answer_id", candidate.AnswerID, "state", candidate.State, "error_code", candidate.ErrorCode)
	return candidate, nil
}

// LoadAnswerReference resolves the in-process Browser-owned answer attachment
// and applies the monotonic close fence. The caller must still validate the
// exact retained conversation operation/message before reading its content.
func (s *Store) LoadAnswerReference(_ context.Context, answerID string) (*seam.BrowserAnswerReference, error) {
	if answerID == "" {
		return nil, fmt.Errorf("browser library: answer id is required")
	}
	if err := s.usable("browser library"); err != nil {
		return nil, err
	}
	return s.mem.answerReference(answerID), nil
}

// LoadAnswerReferenceTx resolves an answer reference for conversation's forward
// admission. The handle is unused; the reference comes from the library store.
func LoadAnswerReferenceTx(_ context.Context, _ any, answerID string) (*seam.BrowserAnswerReference, error) {
	if answerID == "" {
		return nil, fmt.Errorf("browser library: answer id is required")
	}
	m := activeMemory()
	if m == nil {
		return nil, fmt.Errorf("browser library: store was never constructed")
	}
	return m.answerReference(answerID), nil
}

func (m *memory) answerReference(answerID string) *seam.BrowserAnswerReference {
	m.mu.Lock()
	defer m.mu.Unlock()
	if _, closed := m.closes[answerID]; closed {
		return nil
	}
	for _, a := range m.answers {
		if a.ID == answerID {
			ref := a
			return &ref
		}
	}
	return nil
}
