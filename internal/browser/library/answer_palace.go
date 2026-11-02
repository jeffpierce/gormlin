package library

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type answerPalaceRow struct {
	save seam.BrowserAnswerPalaceSave
}

func palaceKey(principalID, answerID string) string { return principalID + "|" + answerID }

// LoadAnswerPalace returns nil,nil when this principal has not saved the answer.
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

// RememberAnswerPalace keeps the outcome of a save so reopening the answer
// shows it without asking Palace again.
func (s *Store) RememberAnswerPalace(save seam.BrowserAnswerPalaceSave) error {
	if err := s.usable("browser answer palace"); err != nil {
		return err
	}
	s.mem.mu.Lock()
	defer s.mem.mu.Unlock()
	s.mem.palace[palaceKey(save.Source.PrincipalID, save.AnswerID)] = &answerPalaceRow{save: save}
	return nil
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
