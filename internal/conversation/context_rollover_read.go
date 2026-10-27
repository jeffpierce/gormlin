package conversation

import (
	"context"
	"database/sql"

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
	view  seam.ContextRollover
	start seam.ContextRolloverStart
}

// readContextRolloverTx returns a copy of one rollover; sql.ErrNoRows when none.
func readContextRolloverTx(_ context.Context, _ catalogReader, id seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	record, ok := hub.rollovers[id]
	if !ok {
		return seam.ContextRollover{}, sql.ErrNoRows
	}
	return record.view, nil
}

func (s *Store) ReadContextPredecessor(ctx context.Context, successorID seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	boot, ok := hub.bootstraps[successorID]
	hub.mu.Unlock()
	if !ok {
		return seam.ContextRollover{}, nil
	}
	return readContextRolloverTx(ctx, nil, boot.command)
}

func (s *Store) ReadContextSuccessor(ctx context.Context, predecessorID seam.OpaqueID) (seam.ContextRollover, error) {
	hub.mu.Lock()
	defer hub.mu.Unlock()
	for _, id := range hub.rolloverOrder {
		if record := hub.rollovers[id]; record.view.Predecessor.ConversationID == predecessorID {
			return record.view, nil
		}
	}
	return seam.ContextRollover{}, nil
}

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
		if view := hub.rollovers[id].view; view.Phase == "started" || view.Phase == "handoff_ready" {
			out = append(out, view)
		}
	}
	return out, nil
}
