package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// setRolloverCause records why a rollover could not go on. The old tab shows
// that cause ('Handoff could not finish: ...') from its context status read,
// which runs on the predecessor's activity push, so the push follows the change.
func (h *contextHub) setRolloverCause(commandID seam.OpaqueID, cause string, phases ...string) {
	h.mu.Lock()
	record, ok := h.rollovers[commandID]
	if !ok {
		h.mu.Unlock()
		return
	}
	for _, phase := range phases {
		if record.view.Phase == phase {
			record.view.Cause, record.view.UpdatedAt = cause, time.Now().UTC()
			predecessor := string(record.view.Predecessor.ConversationID)
			h.mu.Unlock()
			notifyActivity(predecessor)
			return
		}
	}
	h.mu.Unlock()
}

func (s *Store) RecordContextRolloverCause(_ context.Context, commandID seam.OpaqueID, cause string) error {
	if len(cause) > 2048 {
		cause = cause[:2048]
	}
	cause = strings.ToValidUTF8(cause, "")
	hub.setRolloverCause(commandID, cause, "started", "handoff_ready", "committed")
	s.log.Info("conversation.context_rollover.cause", "module", "conversation", "command_id", commandID, "cause_bytes", len(cause))
	return nil
}

// retainRolloverFailure leaves the intent pending and records why the current
// commit attempt could not proceed. The caller returns the original typed
// error; recovery can inspect Cause and retry after the stated condition
// changes.
func retainRolloverFailure(_ context.Context, commandID seam.OpaqueID, cause error) error {
	if cause == nil {
		return nil
	}
	hub.setRolloverCause(commandID, cause.Error(), "handoff_ready")
	return cause
}
