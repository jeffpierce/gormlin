package conversation

import (
	"context"
	"errors"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// prepareRolloverFact runs while catalog/wake admission is locked. A failed acknowledgement keeps
// the attempted candidate and fact; only exact readback plus Sync can confirm it.
func (s *Store) prepareRolloverFact(ctx context.Context, commandID seam.OpaqueID, record *rolloverRecord, view seam.ContextRollover, start seam.ContextRolloverStart, candidate seam.ConversationCoordinate) (rolloverFact, *TranscriptFiles, error) {
	files, err := settledFiles(s.transcriptFiles)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	hub.mu.Lock()
	pending, cause := record.pendingFact, record.pendingErr
	hub.mu.Unlock()
	if pending != nil && cause != nil {
		found, err := reconcileTranscriptFact(context.WithoutCancel(ctx), string(candidate.ConversationID), factRollover, *pending, cause, files)
		if err != nil {
			return rolloverFact{}, nil, errors.Join(cause, err)
		}
		if found {
			notifyActivityContext(ctx, string(candidate.ConversationID))
			return *pending, files, nil
		}
	}
	current, err := readCoordinate(ctx, view.Predecessor.ConversationID)
	if err != nil {
		return rolloverFact{}, nil, err
	}
	if err = rolloverHeadFence(ctx, start, current); err != nil {
		return rolloverFact{}, nil, retainRolloverFailure(ctx, commandID, err)
	}
	var fact rolloverFact
	if pending != nil {
		if pending.View.Predecessor != current {
			return rolloverFact{}, nil, admissionConflict("context_rollover_pending_head_changed", "The predecessor changed while a rollover write was being checked. Review the rollover before retrying.")
		}
		fact = *pending
	} else {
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
		fact = rolloverFact{View: committed, Start: start, Title: base + " (continued)", TitleSource: facts.TitleSource}
		hub.mu.Lock()
		record.pendingFact = &fact
		hub.mu.Unlock()
	}
	if err = files.AppendFact(ctx, string(candidate.ConversationID), factRollover, fact); err != nil {
		var attempted *TranscriptAppendError
		hub.mu.Lock()
		if errors.As(err, &attempted) {
			record.pendingErr = err
		} else {
			record.pendingErr = nil
		}
		hub.mu.Unlock()
		return rolloverFact{}, nil, err
	}
	return fact, files, nil
}
