package library

import (
	"context"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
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

// answerForwardReader is the transitional read handle callers still pass; the
// links now live in process, so it is unused.
type answerForwardReader = any

func LoadAnswerForwardByAnswerTx(_ context.Context, _ answerForwardReader, principal, answerID string) (*AnswerForwardLink, error) {
	if principal == "" || answerID == "" {
		return nil, fmt.Errorf("browser answer forward: principal and answer are required")
	}
	return findForward(func(l AnswerForwardLink) bool { return l.PrincipalID == principal && l.AnswerID == answerID })
}

func LoadAnswerForwardBySourceTx(_ context.Context, _ answerForwardReader, principal, conversation, operation string) (*AnswerForwardLink, error) {
	if principal == "" || conversation == "" || operation == "" {
		return nil, fmt.Errorf("browser answer forward: source identity is required")
	}
	return findForward(func(l AnswerForwardLink) bool {
		return l.PrincipalID == principal && l.SourceConversationID == conversation && l.SourceOperationID == operation
	})
}

func findForward(match func(AnswerForwardLink) bool) (*AnswerForwardLink, error) {
	m := activeMemory()
	if m == nil {
		return nil, fmt.Errorf("browser answer forward: library store was never constructed")
	}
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

// InsertAnswerForwardTx records the in-process link from a retained answer to
// its send. A second send of the same answer or source operation is rejected.
func InsertAnswerForwardTx(_ context.Context, _ *ledger.WriteTx, link AnswerForwardLink) error {
	if link.PrincipalID == "" || link.SourceConversationID == "" || link.SourceOperationID == "" ||
		link.SourceMessageID == "" || link.PayloadDigest == "" || link.AnswerID == "" || link.Destination.ConversationID == "" ||
		link.Destination.StandingAgentID == "" || link.Destination.HeadID == "" || link.StandingRouteID == "" ||
		link.StandingRouteRevision <= 0 || link.AdmittedOperationID == "" || link.AdmittedAt.IsZero() {
		return fmt.Errorf("browser answer forward: invalid link")
	}
	m := activeMemory()
	if m == nil {
		return fmt.Errorf("browser answer forward: library store was never constructed")
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	for _, l := range m.forwards {
		if l.AnswerID == link.AnswerID || (l.PrincipalID == link.PrincipalID && l.SourceConversationID == link.SourceConversationID && l.SourceOperationID == link.SourceOperationID) {
			return fmt.Errorf("browser answer forward: answer %q was already sent", link.AnswerID)
		}
	}
	m.forwards = append(m.forwards, link)
	slog.Default().Info("browser answer forwarded", "module", "browser", "answer_id", link.AnswerID,
		"operation_id", link.AdmittedOperationID, "destination", link.Destination.ConversationID)
	return nil
}
