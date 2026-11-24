package codex

import "fmt"

// close ends the host turn: it cancels the accepted operation, settles every
// pending MCP request and releases callers of unfinished calls with an error.
// Teardown runs once. A later close (a deferred one after an explicit one)
// finds the dispatch already closed and returns, so no caller is released twice.
func (h *hostDispatch) close() {
	select {
	case <-h.closed:
		return
	default:
		close(h.closed)
	}
	h.cancel()
	h.closeProgress()
	h.cancelPendingMCPIntents(fmt.Errorf("host turn closed"))
	for {
		select {
		case request := <-h.mcpCalls:
			if request.reply != nil {
				request.reply(nil, fmt.Errorf("host turn closed"))
			}
		default:
			goto pendingDrained
		}
	}
pendingDrained:
	for id, c := range h.calls {
		if c.response == nil {
			h.log.Warn("codex: host tool unfinished at turn exit", "receipt", true, "call_id", id, "tool", c.call.Name, "result", "incomplete", "effect", "tool call abandoned; waiting callers released with an error")
			for _, reply := range c.replies {
				reply(nil, fmt.Errorf("host turn closed"))
			}
		}
	}
}
