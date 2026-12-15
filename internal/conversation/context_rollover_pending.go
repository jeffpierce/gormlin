package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepareRolloverFact runs while catalog/wake admission is locked. It builds
// the fact from the predecessor as it is now; candidate is the successor of
// an earlier attempt whose append failed (record.pendingFact), so a retry
// writes the same successor again. A failed append marks the record
// retryPending until a retry's append lands (CommitContextRollover).
func (s *Store) prepareRolloverFact(ctx context.Context, commandID seam.OpaqueID, record *rolloverRecord, view seam.ContextRollover, start seam.ContextRolloverStart, candidate seam.ConversationCoordinate) (rolloverFact, *TranscriptFiles, error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	current, err := readCoordinate(ctx, view.Predecessor.ConversationID)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	if err = rolloverHeadFence(ctx, start, current); err != nil {
		return rolloverFact{}, nil, retainRolloverFailure(ctx, commandID, err)
	}
	facts, err := readConversationFacts(ctx, current.ConversationID)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	candidate.StandingAgentID = current.StandingAgentID
	committed := view
	committed.Phase, committed.Successor, committed.Predecessor, committed.UpdatedAt = "committed", &candidate, current, time.Now().UTC()
	// One suffix, however many times the conversation continued.
	base := facts.Title
	for strings.HasSuffix(base, " (continued)") {
		base = strings.TrimSuffix(base, " (continued)")
	}
	grant, delegated, err := s.ReadDelegatedConversationGrant(ctx, current.ConversationID)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	authority := &rolloverAuthority{}
	if delegated {
		authority.Child = &conversationChildAuthority{Grant: grant}
	}
	fact := rolloverFact{View: committed, Start: start, Authority: authority, Title: base + " (continued)", TitleSource: facts.TitleSource}
	hub.mu.Lock()
	record.pendingFact = &fact
	hub.mu.Unlock()
	if err = files.AppendFact(ctx, string(candidate.ConversationID), factRollover, fact); err != nil {
		hub.mu.Lock()
		record.retryPending = true
		hub.mu.Unlock()
		s.log.Info("conversation.context_rollover.retry_pending", "module", "conversation", "command_id", commandID,
			"predecessor_conversation_id", current.ConversationID, "successor_conversation_id", candidate.ConversationID,
			"effect", "archive of these conversations waits until a retry writes the successor's rollover fact")
		return rolloverFact{}, nil, err
	}
	return fact, files, nil
}
