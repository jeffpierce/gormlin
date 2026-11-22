package lanui

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"
)

type inboundPageMessage struct {
	Kind    string          `json:"kind"`
	Payload json.RawMessage `json:"payload"`
}

// Serve joins delivery and shutdown, returning the first failure even when
// socket closure makes the reader/writer report secondary transport errors.
func (p *SocketPageChannel) Serve(ctx context.Context) error {
	if ctx == nil {
		return errors.New("lanui: Serve context is nil")
	}
	p.mu.Lock()
	if p.serve {
		p.mu.Unlock()
		return errors.New("lanui: page channel Serve called more than once")
	}
	p.serve = true
	missingHandler := p.handler == nil
	p.mu.Unlock()
	if missingHandler {
		p.fail(errors.New("lanui: page channel has no inbound handler"))
	}
	var pumps sync.WaitGroup
	if !p.isClosed() {
		pumps.Add(2)
		go func() { defer pumps.Done(); p.finishPump("read", p.readPump()) }()
		go func() { defer pumps.Done(); p.finishPump("write", p.writePump()) }()
	}
	select {
	case <-ctx.Done():
		p.fail(ctx.Err())
	case <-p.closed:
	}
	<-p.stopped
	pumps.Wait()
	p.mu.Lock()
	defer p.mu.Unlock()
	return errors.Join(p.firstCause, p.closeErr)
}

// Exactly one close pump per owned connection, including before Serve. Never
// hold mu over I/O or logging; ingress only publishes the first cause and signal.
func (p *SocketPageChannel) closePump() {
	<-p.closed
	p.mu.Lock()
	cause := p.firstCause
	p.mu.Unlock()
	code, reason := websocket.CloseGoingAway, "page channel closed"
	switch {
	case errors.Is(cause, ErrPageMessageSize):
		code, reason = websocket.CloseMessageTooBig, "message too large"
	case errors.Is(cause, ErrPageProtocol):
		code, reason = websocket.CloseProtocolError, "invalid page message"
	case errors.Is(cause, ErrPageQueueFull):
		code, reason = 1013, "output queue full"
	}
	controlErr := p.conn.WriteControl(websocket.CloseMessage,
		websocket.FormatCloseMessage(code, reason), time.Now().Add(p.opts.WriteTimeout))
	socketErr := p.conn.Close()
	p.mu.Lock()
	p.closeErr = errors.Join(controlErr, socketErr)
	// Release queued payloads even if Serve was never started. In-flight data
	// remains owned by the writer until its now-interrupted write returns.
	// The writer can receive concurrently, so an empty queue must never block.
drain:
	for {
		select {
		case <-p.queue:
		default:
			break drain
		}
	}
	p.mu.Unlock()
	p.report("close", cause)
	if controlErr != nil {
		p.report("close control", controlErr)
	}
	if socketErr != nil {
		p.report("socket close", socketErr)
	}
	close(p.stopped)
}

func (p *SocketPageChannel) finishPump(stage string, err error) {
	p.fail(err)
	if err != nil && !errors.Is(err, ErrPageChannelClosed) {
		p.report(stage, err)
	}
}

// Peer close text and message bodies are untrusted and must never enter logs.
func (p *SocketPageChannel) report(stage string, err error) {
	level := slog.LevelWarn
	if IsViewerDisconnect(err) {
		level = slog.LevelDebug
	}
	var peer *websocket.CloseError
	if errors.As(err, &peer) {
		p.log.Log(context.Background(), level, "lanui page transport", "module", "bridge", "stage", stage, "close_code", peer.Code)
		return
	}
	p.log.Log(context.Background(), level, "lanui page transport", "module", "bridge", "stage", stage, "cause", err.Error())
}
func (p *SocketPageChannel) readPump() error {
	p.conn.SetPongHandler(func(string) error {
		if err := p.conn.SetReadDeadline(time.Now().Add(p.opts.PongTimeout)); err != nil {
			return fmt.Errorf("lanui: pong read deadline: %w", err)
		}
		return nil
	})
	if err := p.conn.SetReadDeadline(time.Now().Add(p.opts.PongTimeout)); err != nil {
		return fmt.Errorf("lanui: initial read deadline: %w", err)
	}
	for {
		if p.isClosed() {
			return ErrPageChannelClosed
		}
		frameType, data, err := p.conn.ReadMessage()
		if err != nil {
			if errors.Is(err, websocket.ErrReadLimit) {
				wrapped := fmt.Errorf("%w: inbound limit=%d: %v", ErrPageMessageSize, p.opts.ReadLimitBytes, err)
				p.fail(wrapped)
				return wrapped
			}
			if websocket.IsCloseError(err, websocket.CloseNormalClosure, websocket.CloseGoingAway) {
				return nil
			}
			return fmt.Errorf("lanui: websocket read: %w", err)
		}
		if frameType != websocket.TextMessage {
			p.fail(fmt.Errorf("%w: binary frame", ErrPageProtocol))
			return fmt.Errorf("%w: binary frame", ErrPageProtocol)
		}
		if int64(len(data)) > p.opts.ReadLimitBytes {
			p.fail(fmt.Errorf("%w: inbound bytes=%d limit=%d", ErrPageMessageSize, len(data), p.opts.ReadLimitBytes))
			return fmt.Errorf("%w: inbound bytes=%d limit=%d", ErrPageMessageSize, len(data), p.opts.ReadLimitBytes)
		}
		var envelope inboundPageMessage
		if err := json.Unmarshal(data, &envelope); err != nil || envelope.Kind == "" || len(envelope.Payload) == 0 || !json.Valid(envelope.Payload) {
			if err == nil {
				err = ErrPageProtocol
			}
			p.fail(fmt.Errorf("%w: malformed envelope (%T)", ErrPageProtocol, err))
			return fmt.Errorf("%w: malformed envelope (%T)", ErrPageProtocol, err)
		}
		p.mu.Lock()
		handler := p.handler
		p.mu.Unlock()
		if handler != nil && !p.isClosed() {
			handler(envelope.Kind, envelope.Payload)
		}
	}
}

func (p *SocketPageChannel) writePump() error {
	ticker := time.NewTicker(p.opts.PingInterval)
	defer ticker.Stop()
	for {
		select {
		case <-p.closed:
			return ErrPageChannelClosed
		case msg := <-p.queue:
			if p.isClosed() {
				return ErrPageChannelClosed
			}
			if err := p.conn.SetWriteDeadline(time.Now().Add(p.opts.WriteTimeout)); err != nil {
				return fmt.Errorf("lanui: write deadline: %w", err)
			}
			if err := p.conn.WriteMessage(websocket.TextMessage, msg.data); err != nil {
				wrapped := fmt.Errorf("lanui: websocket write: %w", err)
				p.fail(wrapped)
				return wrapped
			}
			p.mu.Lock()
			p.queued -= int64(len(msg.data))
			p.queuedMessages--
			p.mu.Unlock()
		case <-ticker.C:
			deadline := time.Now().Add(p.opts.WriteTimeout)
			if err := p.conn.WriteControl(websocket.PingMessage, nil, deadline); err != nil {
				wrapped := fmt.Errorf("lanui: websocket ping: %w", err)
				p.fail(wrapped)
				return wrapped
			}
		}
	}
}
