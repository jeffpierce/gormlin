package codex

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
	"time"
)

// A remote interrupt can beat local process cleanup by a few milliseconds.
// Drain actual host results before the terminal frame; never invent completion
// or block the operator indefinitely on a handler that ignores cancellation.
func (h *hostDispatch) settle(a *Adapter, sink seam.StreamSink, seq *int64, messageID seam.OpaqueID) error {
	h.cancel()
	h.cancelPendingMCPIntents(fmt.Errorf("host operation ended before native MCP intent was matched"))
	if h.inFlight == 0 {
		return nil
	}
	timer := time.NewTimer(2 * time.Second)
	defer timer.Stop()
	for h.inFlight > 0 {
		select {
		case done := <-h.done:
			if err := h.complete(a, done, sink, seq, messageID); err != nil {
				return err
			}
		case <-timer.C:
			h.log.Warn("codex: cancelled host tool settlement expired", "receipt", true, "thread_id", h.session.ProviderSessionID, "turn_id", h.session.ProviderTurnID, "remaining", h.inFlight, "result", "incomplete", "effect", "in-flight tool calls abandoned")
			return nil
		}
	}
	return nil
}
