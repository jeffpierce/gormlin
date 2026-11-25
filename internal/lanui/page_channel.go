package lanui

import (
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/gorilla/websocket"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	pageMessageLimit = int64(64 << 20)
	pageQueueLimit   = int64(128 << 20)
	pageQueueCount   = 64
	// One frame may be a multi-megabyte chat snapshot going to a phone on Wi-Fi
	// that is also uploading an image: 10 s cut those sessions off mid-upload
	// (Jeff, Tue 2026-11-24 13:21). A dead peer is still found by the pong
	// timeout below; this only bounds one write that is making progress.
	pageWriteTimeout = 90 * time.Second
	pagePingInterval = 15 * time.Second
	pagePongTimeout  = 45 * time.Second
)

var (
	ErrPageChannelClosed = errors.New("lanui: page channel closed")
	ErrPageQueueFull     = errors.New("lanui: page output queue full")
	ErrPageProtocol      = errors.New("lanui: invalid websocket page message")
	ErrPageMessageSize   = errors.New("lanui: websocket page message exceeds limit")
)

// PageChannelOptions bounds a single page connection and its pending output.
// Zero values select the LAN contract defaults; negative values are refused.
type PageChannelOptions struct {
	ReadLimitBytes, WriteLimitBytes, QueueLimitBytes int64
	QueueLimitMessages                               int
	WriteTimeout, PongTimeout, PingInterval          time.Duration
}

type queuedPageMessage struct {
	data []byte
}

// SocketPageChannel adapts one already-upgraded socket to the bridge channel.
// The read pump and write pump are the only gorilla data-frame owners.
type SocketPageChannel struct {
	conn *websocket.Conn
	log  *slog.Logger
	opts PageChannelOptions

	mu             sync.Mutex
	queue          chan queuedPageMessage
	queued         int64
	queuedMessages int
	handler        func(string, json.RawMessage)
	serve          bool
	closeErr       error
	firstCause     error
	closed         chan struct{}
	stopped        chan struct{}
}

// NewSocketPageChannel takes ownership of an already-upgraded connection.
func NewSocketPageChannel(conn *websocket.Conn, opts PageChannelOptions, log *slog.Logger) (*SocketPageChannel, error) {
	if conn == nil {
		return nil, errors.New("lanui: websocket connection is nil")
	}
	defaults := PageChannelOptions{
		ReadLimitBytes: pageMessageLimit, WriteLimitBytes: pageMessageLimit,
		QueueLimitBytes: pageQueueLimit, QueueLimitMessages: pageQueueCount,
		WriteTimeout: pageWriteTimeout, PongTimeout: pagePongTimeout, PingInterval: pagePingInterval,
	}
	if err := fillPageOptions(&opts, defaults); err != nil {
		return nil, err
	}
	if opts.ReadLimitBytes > pageMessageLimit || opts.WriteLimitBytes > pageMessageLimit || opts.QueueLimitBytes > pageQueueLimit || opts.QueueLimitMessages > pageQueueCount {
		return nil, errors.New("lanui: page channel limits exceed LAN contract")
	}
	if log == nil {
		log = slog.Default()
	}
	conn.SetReadLimit(opts.ReadLimitBytes)
	p := &SocketPageChannel{conn: conn, log: log, opts: opts,
		queue: make(chan queuedPageMessage, opts.QueueLimitMessages), closed: make(chan struct{}), stopped: make(chan struct{})}
	go p.closePump()
	return p, nil
}

func fillPageOptions(got *PageChannelOptions, defaults PageChannelOptions) error {
	if got.ReadLimitBytes < 0 || got.WriteLimitBytes < 0 || got.QueueLimitBytes < 0 || got.QueueLimitMessages < 0 || got.WriteTimeout < 0 || got.PongTimeout < 0 || got.PingInterval < 0 {
		return errors.New("lanui: page channel options cannot be negative")
	}
	if got.ReadLimitBytes == 0 {
		got.ReadLimitBytes = defaults.ReadLimitBytes
	}
	if got.WriteLimitBytes == 0 {
		got.WriteLimitBytes = defaults.WriteLimitBytes
	}
	if got.QueueLimitBytes == 0 {
		got.QueueLimitBytes = defaults.QueueLimitBytes
	}
	if got.QueueLimitMessages == 0 {
		got.QueueLimitMessages = defaults.QueueLimitMessages
	}
	if got.WriteTimeout == 0 {
		got.WriteTimeout = defaults.WriteTimeout
	}
	if got.PongTimeout == 0 {
		got.PongTimeout = defaults.PongTimeout
	}
	if got.PingInterval == 0 {
		got.PingInterval = defaults.PingInterval
	}
	if got.PingInterval >= got.PongTimeout {
		return errors.New("lanui: ping interval must be shorter than pong timeout")
	}
	return nil
}

// PostToPage serializes the existing nested bridge envelope and only enqueues it.
func (p *SocketPageChannel) PostToPage(_ seam.ModuleName, kind string, payload any) error {
	data, err := json.Marshal(struct {
		Kind    string `json:"kind"`
		Payload any    `json:"payload"`
	}{kind, payload})
	if err != nil {
		return fmt.Errorf("lanui: encode page message: %w", err)
	}
	if int64(len(data)) > p.opts.WriteLimitBytes {
		err := fmt.Errorf("%w: outbound bytes=%d limit=%d", ErrPageMessageSize, len(data), p.opts.WriteLimitBytes)
		p.fail(err)
		return err
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.isClosed() {
		return ErrPageChannelClosed
	}
	if p.queued+int64(len(data)) > p.opts.QueueLimitBytes || p.queuedMessages >= p.opts.QueueLimitMessages {
		p.failLocked(ErrPageQueueFull)
		return fmt.Errorf("%w: queued_bytes=%d message_bytes=%d queued_messages=%d", ErrPageQueueFull, p.queued, len(data), p.queuedMessages)
	}
	p.queue <- queuedPageMessage{data: data}
	p.queued += int64(len(data))
	p.queuedMessages++
	return nil
}

// QueuedBytes is what has been accepted for this socket but not yet written
// out. The message being written still counts until its write returns.
// A producer that can wait (the frame stream) reads this before posting so a
// slow phone link delays frames instead of overflowing the queue, which closes
// the session.
func (p *SocketPageChannel) QueuedBytes() int64 {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queued
}

// QueuedMessages is the count of accepted, unwritten messages; the queue also
// closes the session at its message limit, however small the messages are.
func (p *SocketPageChannel) QueuedMessages() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.queuedMessages
}

// OnPageMessage registers the sole inbound bridge callback.
func (p *SocketPageChannel) OnPageMessage(handler func(kind string, raw json.RawMessage)) {
	p.mu.Lock()
	defer p.mu.Unlock()
	if p.handler != nil || handler == nil {
		return
	}
	p.handler = handler
}

// Close fences immediately and requests asynchronous socket shutdown. It never
// joins pumps: an inbound callback may call Close. Serve joins and reports errors.
func (p *SocketPageChannel) Close() error {
	p.fail(ErrPageChannelClosed)
	return nil
}

func (p *SocketPageChannel) fail(cause error) {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.failLocked(cause)
}

// Caller holds mu. No socket or diagnostic I/O is permitted on this path.
func (p *SocketPageChannel) failLocked(cause error) {
	if p.isClosed() {
		return
	}
	if cause == nil {
		cause = ErrPageChannelClosed
	}
	p.firstCause = cause
	close(p.closed)
}
func (p *SocketPageChannel) isClosed() bool {
	select {
	case <-p.closed:
		return true
	default:
		return false
	}
}
