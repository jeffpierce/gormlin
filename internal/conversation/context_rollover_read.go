package conversation

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// contextRolloverAttachment is the attachment a rollover was requested from.
type contextRolloverAttachment struct {
	Endpoint           seam.SurfaceEndpoint `json:"endpoint"`
	AttachmentID       seam.OpaqueID        `json:"attachment_id"`
	AttachmentRevision int64                `json:"attachment_revision"`
	ConversationID     seam.OpaqueID        `json:"conversation_id"`
}

// rolloverRecord is one rollover intent in this process: the view returned to
// callers plus the request it was started from. Rollover intents end with the
// process; the successor conversation they mint is a transcript.
type rolloverRecord struct {
	view        seam.ContextRollover
	start       seam.ContextRolloverStart
	pendingFact *rolloverFact
	// settling keeps a committed successor visible to the in-process recovery
	// loop until its setup and pending-inbox rehome have both finished.
	settling bool
	// retryPending is set when the successor's rollover fact append failed and
	// cleared when a retry's append lands. The retry reads the predecessor's
	// active transcript, so archive waits for it (rolloverSettlementPending).
	retryPending bool
	// preparing prevents advancement until child closeout markers are durable.
	preparing bool
	setupFact *rolloverSetupFactAttempt
}

// readContextRollover returns a copy of one rollover; errNotFound when none.
func readContextRollover(_ context.Context, id seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	record, ok := hub.rollovers[id]
	if !ok {
		return seam.ContextRollover{}, errNotFound
	}
	return record.view, nil
}

// ReadContextPredecessor returns the rollover that continued into successorID,
// or the zero view when no recorded link names it.
func (s *Store) ReadContextPredecessor(_ context.Context, successorID seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	boot, ok := hub.bootstraps[successorID]
	if !ok {
		return seam.ContextRollover{}, nil
	}
	record, ok := hub.rollovers[boot.command]
	if !ok {
		return seam.ContextRollover{}, errNotFound
	}
	return record.view, nil
}

// ReadContextSuccessor returns the newest rollover leaving predecessorID, in
// any phase, or the zero view when none is recorded.
func (s *Store) ReadContextSuccessor(_ context.Context, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	record, _ := newestRolloverLocked(func(v seam.ContextRollover) bool { return v.Predecessor.ConversationID == predecessorID })
	if record == nil {
		return seam.ContextRollover{}, nil
	}
	return record.view, nil
}

// ReadContextBootstrap returns the handoff a successor was seeded with; empty
// when no recorded link names it.
func (s *Store) ReadContextBootstrap(_ context.Context, successorID seam.OpaqueID) (string, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	return hub.bootstraps[successorID].content, nil
}

func (s *Store) ListPendingContextRollovers(context.Context) ([]seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	out := []seam.ContextRollover{}
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; !record.preparing && (record.view.Phase == "started" || record.view.Phase == "handoff_ready" || (record.view.Phase == "committed" && record.settling)) {
			out = append(out, record.view)
		}
	}
	return out, nil
}
