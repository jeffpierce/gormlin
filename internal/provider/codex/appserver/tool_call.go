package appserver

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"sync"
)

const (
	maxDeferredToolCalls       = 8
	maxSharedDeferredToolCalls = 128
	maxRejectionWrites         = 32
)

func newConn(opts Options, w io.WriteCloser, r io.Reader) *Conn {
	deferredLimit := maxDeferredToolCalls
	if opts.SharedParticipants {
		deferredLimit = maxSharedDeferredToolCalls
	}
	c := &Conn{opts: opts, w: w, pending: map[int64]chan envelope{}, done: make(chan struct{}), deferredLimit: deferredLimit, maxPending: deferredLimit, deferredWrite: make(chan deferredWrite, deferredLimit), rejectionWrite: make(chan deferredWrite, maxRejectionWrites)}
	if opts.SharedParticipants {
		c.sharedWrites = make(chan sharedWrite, maxSharedWrites)
		go c.sharedWriteLoop()
	}
	go c.deferredReplyLoop()
	go c.rejectionReplyLoop()
	go c.readLoop(r)
	return c
}

func (c *Conn) finish() {
	c.closeOnce.Do(func() {
		if gate := c.authGate.Load(); gate != nil {
			gate.fail("process_closed")
		}
		c.deferredMu.Lock()
		close(c.done)
		c.deferredMu.Unlock()
	})
}

func (c *Conn) answerToolCall(env envelope) {
	if !validToolRequestID(env.ID) {
		c.queueToolError(env.ID, "tool call request unavailable")
		return
	}
	h := c.opts.OnToolCall
	if h == nil {
		c.queueToolError(env.ID, "tool call authority unavailable")
		return
	}
	reply, ok := c.reserveHostToolCall(env.ID)
	if !ok {
		c.queueToolError(env.ID, "tool call capacity unavailable")
		return
	}
	params := append(json.RawMessage(nil), env.Params...)
	accepted := false
	panicked := false
	func() {
		defer func() {
			if recover() != nil {
				panicked = true
			}
		}()
		accepted = h(params, reply.reply)
	}()
	if panicked {
		reply.reply(nil, errors.New("tool call handler failed"))
		return
	}
	if !accepted {
		reply.refuse()
	}
}

func validToolRequestID(raw json.RawMessage) bool {
	raw = bytes.TrimSpace(raw)
	if len(raw) == 0 || len(raw) > 512 {
		return false
	}
	if raw[0] == '"' {
		var s string
		return json.Unmarshal(raw, &s) == nil
	}
	if (raw[0] < '0' || raw[0] > '9') && raw[0] != '-' {
		return false
	}
	var n json.Number
	return json.Unmarshal(raw, &n) == nil
}

type deferredWrite struct {
	reply  *deferredToolReply
	id     json.RawMessage
	result any
	err    error
}

type deferredToolReply struct {
	conn      *Conn
	id        json.RawMessage
	once      sync.Once
	unbounded bool
}

func (c *Conn) reserveToolCall(id json.RawMessage) (*deferredToolReply, bool) {
	c.deferredMu.Lock()
	defer c.deferredMu.Unlock()
	select {
	case <-c.done:
		return nil, false
	default:
	}
	if c.deferredCount >= c.deferredLimit {
		return nil, false
	}
	c.deferredCount++
	return &deferredToolReply{conn: c, id: append(json.RawMessage(nil), id...)}, true
}

func (r *deferredToolReply) reply(result any, err error) {
	if r == nil || r.conn == nil {
		return
	}
	r.once.Do(func() {
		c := r.conn
		select {
		case <-c.done:
			r.release()
			slog.Debug("codex app-server: deferred tool reply arrived after close", "module", "provider.codex", "cause_type", "late_tool_reply")
			return
		default:
		}
		item := deferredWrite{reply: r, id: r.id, result: result, err: err}
		queue := c.deferredWrite
		if c.opts.SharedParticipants && err != nil {
			queue = c.rejectionWrite
		}
		if r.unbounded {
			c.enqueueHostReply(queue, item)
			return
		}
		select {
		case queue <- item:
		default:
			r.release()
			slog.Warn("codex app-server: deferred tool reply queue full", "module", "provider.codex", "cause_type", "tool_reply_overflow", "effect", "tool reply dropped")
			if c.opts.SharedParticipants {
				c.setReadErr(errors.New("appserver: tool reply capacity unavailable"))
			}
			go c.Close()
		}
	})
}

func (c *Conn) queueToolError(id json.RawMessage, message string) {
	item := deferredWrite{id: append(json.RawMessage(nil), id...), err: errors.New(message)}
	select {
	case c.rejectionWrite <- item:
	default:
		c.setReadErr(errors.New("appserver: rejection writer capacity unavailable"))
		go c.Close()
	}
}

func (r *deferredToolReply) refuse() {
	if r == nil || r.conn == nil {
		return
	}
	r.once.Do(func() {
		c := r.conn
		item := deferredWrite{reply: r, id: r.id, err: errors.New("tool call refused")}
		if r.unbounded {
			c.enqueueHostReply(c.rejectionWrite, item)
			return
		}
		select {
		case c.rejectionWrite <- item:
		default:
			r.release()
			c.setReadErr(errors.New("appserver: rejection writer capacity unavailable"))
			go c.Close()
		}
	})
}

func (c *Conn) releaseDeferred() {
	c.deferredMu.Lock()
	if c.deferredCount > 0 {
		c.deferredCount--
	}
	c.deferredMu.Unlock()
}

func (c *Conn) rejectionReplyLoop() {
	for {
		select {
		case <-c.done:
			return
		case item := <-c.rejectionWrite:
			if err := c.write(errorResponse{ID: item.id, Error: rpcError{Code: codeInternalError, Message: "tool call refused"}}); err != nil {
				if item.reply != nil {
					item.reply.release()
				}
				c.setReadErr(errors.New("appserver: rejection writer failed"))
				go c.Close()
				return
			}
			if item.reply != nil {
				item.reply.release()
			}
		}
	}
}

func (c *Conn) deferredReplyLoop() {
	for {
		select {
		case <-c.done:
			return
		case item := <-c.deferredWrite:
			select {
			case <-c.done:
				if item.reply != nil {
					item.reply.release()
				}
				continue
			default:
			}
			var writeErr error
			if item.err != nil {
				writeErr = c.write(errorResponse{ID: item.id, Error: rpcError{Code: codeInternalError, Message: "tool call failed"}})
			} else {
				if item.result == nil {
					item.result = struct{}{}
				}
				writeErr = c.write(response{ID: item.id, Result: item.result})
			}
			if item.reply != nil {
				item.reply.release()
			}
			if writeErr != nil {
				slog.Warn("codex app-server: deferred tool reply write failed", "module", "provider.codex", "cause_type", "tool_reply_write_failed", "effect", "connection closed; turn fails")
				_ = c.Close()
			}
		}
	}
}
