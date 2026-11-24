package codex

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
)

type hostCallProgress struct {
	requestCtx context.Context
	mailbox    toolprogress.Mailbox
}

func (h *hostDispatch) closeProgress() {
	for _, progress := range h.progress {
		progress.mailbox.Close()
	}
	clear(h.progress)
}

// Only awaitTurn drains mailboxes, using the same sequence as the start,
// completion and provider notifications for the turn.
func (h *hostDispatch) emitProgress(a *Adapter, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) error {
	for id, progress := range h.progress {
		if h.ctx.Err() != nil || len(h.done) != 0 {
			return nil // Let the turn select handle Stop or queued completions.
		}
		if progress.requestCtx != nil && progress.requestCtx.Err() != nil {
			progress.mailbox.Close()
			continue
		}
		note := progress.mailbox.Take(h.ctx, time.Now())
		if note == "" {
			continue
		}
		if err := a.emitToolProgress(sink, seq, messageID, &id, note, nil); err != nil {
			h.log.Warn("codex: host tool progress stream failed", "tool_call_id", id, "sequence", *seq, "error", err)
			return fmt.Errorf("codex: emit host tool progress for %s: %w", id, err)
		}
		h.log.Debug("codex: host tool progress streamed", "tool_call_id", id, "sequence", *seq-1)
	}
	return nil
}
