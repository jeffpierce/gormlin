package appserver

import "encoding/json"

// Dynamic tool work has no per-turn or concurrent admission budget. Keep
// token-refresh/approval/RPC bounds separate from ordinary host execution.
func (c *Conn) reserveHostToolCall(id json.RawMessage) (*deferredToolReply, bool) {
	c.deferredMu.Lock()
	defer c.deferredMu.Unlock()
	select {
	case <-c.done:
		return nil, false
	default:
	}
	return &deferredToolReply{conn: c, id: append(json.RawMessage(nil), id...), unbounded: true}, true
}
func (r *deferredToolReply) release() {
	if !r.unbounded {
		r.conn.releaseDeferred()
	}
}

// Backpressure waits off the reader/dispatch goroutine. A full transport
// buffer cannot discard an accepted effect's reply or close its connection.
// Connection closure releases every waiter; the reply remains single-use.
func (c *Conn) enqueueHostReply(queue chan deferredWrite, item deferredWrite) {
	select {
	case <-c.done:
		return
	case queue <- item:
		return
	default:
	}
	go func() {
		select {
		case <-c.done:
		case queue <- item:
		}
	}()
}
