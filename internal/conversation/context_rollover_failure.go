package conversation

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (h *contextHub) setRolloverCause(commandID seam.OpaqueID, cause string, phases ...string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	record, ok := h.rollovers[commandID]
	if !ok {
		return
	}
	for _, phase := range phases {
		if record.view.Phase == phase {
			record.view.Cause, record.view.UpdatedAt = cause, time.Now().UTC()
			return
		}
	}
}

func (s *Store) RecordContextRolloverCause(_ context.Context, commandID seam.OpaqueID, cause string) error {
	if len(cause) > 2048 {
		cause = cause[:2048]
	}
	cause = strings.ToValidUTF8(cause, "")
	hub.setRolloverCause(commandID, cause, "started", "handoff_ready")
	s.log.Info("conversation.context_rollover.cause", "module", "conversation", "command_id", commandID, "cause_bytes", len(cause))
	return nil
}

// retainRolloverFailure leaves the intent pending and records why the current
// commit attempt could not proceed. The caller returns the original typed
// error; recovery can inspect Cause and retry after the stated condition
// changes.
func retainRolloverFailure(_ context.Context, _ *ledger.WriteTx, commandID seam.OpaqueID, cause error) error {
	if cause == nil {
		return nil
	}
	hub.setRolloverCause(commandID, cause.Error(), "handoff_ready")
	return cause
}
