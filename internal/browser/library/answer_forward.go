package library

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type AnswerForwardLink struct {
	PrincipalID, SourceConversationID, SourceOperationID, SourceMessageID string
	PayloadDigest, AnswerID                                               string
	Destination                                                           seam.ConversationCoordinate
	StandingRouteID                                                       seam.OpaqueID
	StandingRouteRevision                                                 int64
	AdmittedOperationID                                                   seam.OpaqueID
	AdmittedAt                                                            time.Time
}

// LoadAnswerForwardByAnswer returns the send already admitted for this answer,
// or nil when the answer was never sent.
func (s *Store) LoadAnswerForwardByAnswer(_ context.Context, principal, answerID string) (*AnswerForwardLink, error) {
	if principal == "" || answerID == "" {
		return nil, fmt.Errorf("browser answer forward: principal and answer are required")
	}
	return s.findForward(func(l AnswerForwardLink) bool { return l.PrincipalID == principal && l.AnswerID == answerID })
}

// LoadAnswerForwardBySource returns the send already admitted for this source
// operation, or nil when none was.
func (s *Store) LoadAnswerForwardBySource(_ context.Context, principal, conversation, operation string) (*AnswerForwardLink, error) {
	if principal == "" || conversation == "" || operation == "" {
		return nil, fmt.Errorf("browser answer forward: source identity is required")
	}
	return s.findForward(func(l AnswerForwardLink) bool {
		return l.PrincipalID == principal && l.SourceConversationID == conversation && l.SourceOperationID == operation
	})
}

func (s *Store) findForward(match func(AnswerForwardLink) bool) (*AnswerForwardLink, error) {
	if err := s.usable("browser answer forward"); err != nil {
		return nil, err
	}
	m := s.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.forwards {
		if match(l) {
			link := l
			return &link, nil
		}
	}
	return nil, nil
}

// InsertAnswerForward records the in-process link from a retained answer to
// its send. A second send of the same answer or source operation is rejected.
func (s *Store) InsertAnswerForward(_ context.Context, link AnswerForwardLink) error {
	if link.PrincipalID == "" || link.SourceConversationID == "" || link.SourceOperationID == "" ||
		link.SourceMessageID == "" || link.PayloadDigest == "" || link.AnswerID == "" || link.Destination.ConversationID == "" ||
		link.Destination.StandingAgentID == "" || link.Destination.HeadID == "" || link.StandingRouteID == "" ||
		link.StandingRouteRevision <= 0 || link.AdmittedOperationID == "" || link.AdmittedAt.IsZero() {
		return fmt.Errorf("browser answer forward: invalid link")
	}
	if err := s.usable("browser answer forward"); err != nil {
		return err
	}
	m := s.mem
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.forwards {
		if l.AnswerID == link.AnswerID || (l.PrincipalID == link.PrincipalID && l.SourceConversationID == link.SourceConversationID && l.SourceOperationID == link.SourceOperationID) {
			slog.Default().Warn("browser answer forward rejected", "module", "browser", "answer_id", link.AnswerID,
				"cause", "already_sent", "prior_operation_id", l.AdmittedOperationID)
			return fmt.Errorf("browser answer forward: answer %q was already sent", link.AnswerID)
		}
	}
	m.forwards = append(m.forwards, link)
	slog.Default().Info("browser answer forwarded", "module", "browser", "answer_id", link.AnswerID,
		"operation_id", link.AdmittedOperationID, "destination", link.Destination.ConversationID)
	return nil
}
