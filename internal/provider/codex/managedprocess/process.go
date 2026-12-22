package managedprocess

import (
	"context"
	"encoding/json"
	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedhome"
	"github.com/jeffpierce/gormlin/internal/seam"
	"log/slog"
	"sync"
	"sync/atomic"
)

// Event is a copied provider message for the trusted adapter consumer.
// Its payload is never included in this owner's diagnostics.
type Event struct {
	Method   string
	Params   json.RawMessage
	Request  bool
	Answered bool
	Decision string
	Reply    func(any, error)
	ref      *eventRef
}

type Process struct {
	gate        *appserver.CapturedAuthSession
	lease       *managedhome.Lease
	releaseSlot func(bool)
	affinity    seam.NativeHomeAffinity
	pid         int
	log         *slog.Logger
	events      chan Event
	eventMu     sync.Mutex
	eventBytes  int
	failed      chan struct{}
	done        chan struct{}
	stopping    chan struct{}
	consumed    atomic.Bool
	failOnce    sync.Once
	closeOnce   sync.Once
	closed      atomic.Bool
	shared      bool
	closeErr    error
	// userAgent is the app-server's initialize userAgent; it names the Codex
	// version that is answering (receipts quote only its version token).
	userAgent string
	// launchedFiles is what Codex runs from, seen before its first turn.
	launchedFiles    []string
	launchedFilesErr error

	subscribeRetry func(string) (<-chan appserver.RetryObservation, func())
}

// SubscribeRetry observes sampling retries on this process for the given turn.
func (p *Process) SubscribeRetry(turnID string) (<-chan appserver.RetryObservation, func()) {
	if p == nil || p.closed.Load() || p.subscribeRetry == nil {
		return nil, func() {}
	}
	return p.subscribeRetry(turnID)
}

// UserAgent is the app-server's initialize userAgent.
func (p *Process) UserAgent() string {
	if p == nil {
		return ""
	}
	return p.userAgent
}

// LaunchedFiles is appserver.Conn.LaunchedFiles as it was when Codex started.
func (p *Process) LaunchedFiles() ([]string, error) { return p.launchedFiles, p.launchedFilesErr }

func (p *Process) PID() int {
	if p == nil {
		return 0
	}
	return p.pid
}
func (p *Process) Affinity() seam.NativeHomeAffinity {
	if p == nil {
		return seam.NativeHomeAffinity{}
	}
	return p.affinity
}
func (p *Process) Notifications() <-chan Event { p.consumed.Store(true); return p.events }
func (p *Process) Done() <-chan struct{}       { return p.done }

// Ended closes when this process and what it started have ended. Unlike Done it
// keeps that meaning for a participant of a shared process.
func (p *Process) Ended() <-chan struct{} { return p.done }

// Failure preserves semantic output loss independently of successful cleanup.
func (p *Process) Failure() error {
	if p == nil {
		return failure("process_closed")
	}
	select {
	case <-p.failed:
		return failure("notification_overflow")
	default:
		return nil
	}
}
func (p *Process) Do(ctx context.Context, method string, params, out any) error {
	if p == nil || p.closed.Load() || p.gate == nil {
		return failure("process_closed")
	}
	select {
	case <-p.failed:
		return failure("notification_overflow")
	default:
	}
	if ctx == nil {
		return failure("request_context_invalid")
	}
	if p.shared {
		return p.gate.Do(ctx, method, params, out)
	}
	var callState atomic.Uint32 // 0 active, 1 completed, 2 cancellation owns cleanup
	callDone := make(chan struct{})
	defer close(callDone)
	// A stopped reader can block a pipe write before Conn.Do reaches its select.
	// Closing the owned job on cancellation breaks that write as well.
	go func() {
		select {
		case <-ctx.Done():
			if callState.CompareAndSwap(0, 2) {
				_ = p.Close()
			}
		case <-callDone:
		}
	}()
	err := p.gate.Do(ctx, method, params, out)
	if !callState.CompareAndSwap(0, 1) {
		if closeErr := p.Close(); closeErr != nil {
			return closeErr
		}
		return failure("request_cancelled")
	}
	if err != nil && p.gate.State() == appserver.AuthStateFailed {
		if closeErr := p.Close(); closeErr != nil {
			return closeErr
		}
	}
	if ctx.Err() != nil {
		if closeErr := p.Close(); closeErr != nil {
			return closeErr
		}
		return failure("request_cancelled")
	}
	return err
}
func (p *Process) Close() error {
	if p == nil {
		return nil
	}
	p.closeOnce.Do(func() {
		p.closed.Store(true)
		if p.stopping != nil {
			close(p.stopping)
		}
		if p.gate != nil {
			p.closeErr = p.gate.Close()
		}
		treeExited := p.closeErr == nil
		if p.closeErr != nil {
			_ = p.lease.Abandon()
			p.closeErr = failure("process_cleanup_unconfirmed")
		} else if err := p.lease.Release(); err != nil {
			_ = p.lease.Abandon()
			p.closeErr = failure("home_release_failed")
		}
		if p.releaseSlot != nil {
			p.releaseSlot(p.closeErr != nil)
		}
		p.log.Info("managed Codex process closed", "module", "provider.codex.managed", "home_id", p.affinity.HomeID, "pid", p.pid, "tree_exit_confirmed", treeExited, "home_released", p.closeErr == nil)
		close(p.done)
	})
	return p.closeErr
}

func (p *Process) releaseQueuedEvents() {
	p.eventMu.Lock()
	p.closed.Store(true)
	var queued []Event
	for {
		select {
		case event, ok := <-p.events:
			if !ok {
				p.eventMu.Unlock()
				for _, event := range queued {
					event.Release()
				}
				return
			}
			queued = append(queued, event)
		default:
			p.eventMu.Unlock()
			for _, event := range queued {
				event.Release()
			}
			return
		}
	}
}

// maxQueuedEventBytes bounds the host memory held by events that were read
// but not yet routed. It is reached only when routing has stopped; an event
// returns its bytes as soon as it is routed.
const maxQueuedEventBytes = 256 << 20

func (p *Process) enqueue(method string, params json.RawMessage, request bool) bool {
	return p.enqueueRequest(method, params, request, false, "", nil)
}
func (p *Process) enqueueRequest(method string, params json.RawMessage, request, answered bool, decision string, reply func(any, error)) bool {
	if len(params) > appserver.MaxFrameBytes {
		p.overflow("event_payload_exceeded", method, len(params))
		return false
	}
	if len(method) > 256 {
		p.overflow("protocol_method_too_long", "", len(params))
		return false
	}
	event := Event{Method: method, Params: append(json.RawMessage(nil), params...), Request: request,
		Answered: answered, Decision: decision, Reply: reply}
	return p.enqueueEvent(event, len(params), method)
}

func (p *Process) enqueueEvent(event Event, size int, method string) bool {
	p.eventMu.Lock()
	if p.closed.Load() {
		p.eventMu.Unlock()
		return false
	}
	if p.eventBytes+size > maxQueuedEventBytes {
		p.eventMu.Unlock()
		p.overflow("event_buffer_budget_exceeded", method, size)
		return false
	}
	p.eventBytes += size
	event.ref = newEventRef(func() {
		p.eventMu.Lock()
		p.eventBytes -= size
		p.eventMu.Unlock()
	})
	select {
	case p.events <- event:
		p.eventMu.Unlock()
		return true
	default:
	}
	p.eventMu.Unlock()
	if !p.consumed.Load() {
		// Nothing reads events until the process is open; a full queue then
		// means the open itself cannot complete.
		event.Release()
		p.overflow("event_queue_full", method, size)
		return false
	}
	return p.waitForConsumer(event, method)
}

func (p *Process) enqueueToolCall(params json.RawMessage, reply func(any, error)) bool {
	if reply == nil {
		return false
	}
	if len(params) > appserver.MaxFrameBytes {
		p.overflow("event_payload_exceeded", appserver.ReqToolCall, len(params))
		return false
	}
	event := Event{Method: appserver.ReqToolCall, Params: append(json.RawMessage(nil), params...), Request: true, Reply: reply}
	return p.enqueueEvent(event, len(params), appserver.ReqToolCall)
}

func (p *Process) overflow(reason, method string, payloadBytes int) {
	p.failOnce.Do(func() {
		p.eventMu.Lock()
		queuedBytes := p.eventBytes
		p.eventMu.Unlock()
		attrs := []any{"module", "provider.codex.managed", "home_id", p.affinity.HomeID,
			"cause_type", "notification_overflow", "overflow_reason", reason,
			"payload_bytes", payloadBytes, "frame_limit_bytes", appserver.MaxFrameBytes,
			"queued_payload_bytes", queuedBytes, "payload_budget_bytes", maxQueuedEventBytes,
			"queue_depth", len(p.events), "queue_capacity", cap(p.events)}
		if method != "" && len(method) <= 256 {
			attrs = append(attrs, "method", method)
		}
		p.log.Warn("managed Codex notification queue held", append(attrs, "effect", "managed Codex process failed; turn ends with an error")...)
		close(p.failed)
	})
}
