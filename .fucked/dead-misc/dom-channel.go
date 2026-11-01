package dom

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
)

const (
	// Marker is the prefix emitted by every DOM measurement script.
	Marker = "GORMLIN-DOM:"

	// MaxPayloadBytes bounds one console result before it reaches a decoder.
	MaxPayloadBytes = 256 * 1024

	maxBufferedResults = 64
)

// ConsoleEvent is the small console callback shape supplied by the browser
// host. Source and Line are retained for callers that need browser evidence;
// correlation uses Message only.
type ConsoleEvent struct {
	Source  string
	Line    int
	Message string
}

// Evaluator is the DOM bridge's host-facing evaluation seam. The host runs
// Eval in the page and forwards console callbacks on Console. A shared
// Correlator must be used when evaluations can overlap; NewEvaluator wires
// both sides together for that case.
type Evaluator struct {
	Eval       func(js string) error
	Console    <-chan ConsoleEvent
	Correlator *Correlator
}

// NewEvaluator constructs the evaluator consumed by Snapshot, Text, and
// ResolveTarget. The channel is caller-owned and is never closed by this
// package.
func NewEvaluator(eval func(js string) error, console <-chan ConsoleEvent) Evaluator {
	return Evaluator{
		Eval:       eval,
		Console:    console,
		Correlator: NewCorrelator(console),
	}
}

// ErrTruncated is the typed receipt for a console payload over the wire cap.
// Received and Cap are byte counts, matching the UTF-8 bytes presented by the
// host callback rather than a character count.
type ErrTruncated struct {
	Received int `json:"received"`
	Cap      int `json:"cap"`
}

func (e ErrTruncated) Error() string {
	return fmt.Sprintf("DOM console payload truncated: received=%d cap=%d", e.Received, e.Cap)
}

var (
	errNilConsole  = errors.New("DOM console channel is nil")
	errConsoleDone = errors.New("DOM console channel closed before the result")
)

// Correlator routes marked console messages to the request that owns the
// correlation ID. One pump owns reads from the caller-supplied channel, so
// concurrent Await calls cannot steal one another's messages.
type Correlator struct {
	events <-chan ConsoleEvent

	mu       sync.Mutex
	pending  map[string]chan correlationResult
	buffered map[string]correlationResult
	closed   error
}

type correlationResult struct {
	payload json.RawMessage
	err     error
}

// Correlator IDs are process-unique and opaque to the page. The marker still
// carries the ID as a string so no browser numeric conversion can alter it.
var correlationSequence atomic.Uint64

// NewCorrelator starts a single reader for events. The caller retains channel
// ownership and remains responsible for closing it after the host stops.
func NewCorrelator(events <-chan ConsoleEvent) *Correlator {
	c := &Correlator{
		events:   events,
		pending:  make(map[string]chan correlationResult),
		buffered: make(map[string]correlationResult),
	}
	if events == nil {
		c.closed = errNilConsole
		return c
	}
	go c.pump()
	return c
}

// NewID reserves a new request ID before the evaluator is called. Reserving
// first closes the race where a synchronous host emits the console event
// before the caller reaches Await.
func (c *Correlator) NewID() string {
	id := "dom-" + strconv.FormatUint(correlationSequence.Add(1), 10)
	if err := c.Reserve(id); err != nil {
		return ""
	}
	return id
}

// Reserve makes an explicit ID awaitable. It is useful when the caller owns
// correlation IDs, and is also what NewID uses internally.
func (c *Correlator) Reserve(id string) error {
	if strings.TrimSpace(id) == "" {
		return errors.New("DOM correlation ID is empty")
	}

	c.mu.Lock()
	defer c.mu.Unlock()
	if c.closed != nil {
		return c.closed
	}
	if _, exists := c.pending[id]; exists {
		return fmt.Errorf("DOM correlation ID %q is already reserved", id)
	}
	ch := make(chan correlationResult, 1)
	if _, ok := c.buffered[id]; ok {
		// Await reads the buffered result directly. Keeping it here also
		// lets Await succeed after the source channel has closed.
		return nil
	}
	c.pending[id] = ch
	slog.Debug("dom correlation reserved", "module", "browser.dom", "op_id", id)
	return nil
}

// Forget releases a request after evaluation failed before a console result
// could arrive. A late message is bounded in the unmatched-result buffer.
func (c *Correlator) Forget(id string) {
	c.mu.Lock()
	delete(c.pending, id)
	c.mu.Unlock()
}

// Await waits for the marked JSON payload for id. Unmarked console messages
// and messages for other IDs are not returned. A ready result wins a
// simultaneous context cancellation, preserving an observed far-side result.
func (c *Correlator) Await(ctx context.Context, id string) (json.RawMessage, error) {
	if ctx == nil {
		return nil, errors.New("DOM await context is nil")
	}
	if strings.TrimSpace(id) == "" {
		return nil, errors.New("DOM correlation ID is empty")
	}
	if err := ctx.Err(); err != nil {
		return nil, err
	}

	c.mu.Lock()
	if result, ok := c.buffered[id]; ok {
		delete(c.buffered, id)
		c.mu.Unlock()
		return result.payload, result.err
	}
	ch, ok := c.pending[id]
	if !ok {
		if c.closed != nil {
			err := c.closed
			c.mu.Unlock()
			return nil, err
		}
		ch = make(chan correlationResult, 1)
		c.pending[id] = ch
	}
	c.mu.Unlock()

	select {
	case result := <-ch:
		c.removePending(id, ch)
		return result.payload, result.err
	case <-ctx.Done():
		// Prefer a result that became ready alongside cancellation.
		select {
		case result := <-ch:
			c.removePending(id, ch)
			return result.payload, result.err
		default:
		}
		c.mu.Lock()
		if current, exists := c.pending[id]; exists && current == ch {
			delete(c.pending, id)
		}
		c.mu.Unlock()
		slog.Debug("dom correlation cancelled", "module", "browser.dom", "op_id", id)
		return nil, ctx.Err()
	}
}

// AwaitSnapshot decodes one correlated snapshot payload.
func (c *Correlator) AwaitSnapshot(ctx context.Context, id string) ([]SnapshotElement, error) {
	raw, err := c.Await(ctx, id)
	if err != nil {
		return nil, err
	}
	return decodeSnapshot(raw)
}

// AwaitText decodes one correlated readable-text payload.
func (c *Correlator) AwaitText(ctx context.Context, id string) (TextResult, error) {
	raw, err := c.Await(ctx, id)
	if err != nil {
		return TextResult{}, err
	}
	return decodeText(raw)
}

// AwaitTarget decodes one correlated target payload.
func (c *Correlator) AwaitTarget(ctx context.Context, id string) (TargetResult, error) {
	raw, err := c.Await(ctx, id)
	if err != nil {
		return TargetResult{}, err
	}
	return decodeTarget(raw)
}

func (c *Correlator) pump() {
	for event := range c.events {
		id, payload, ok := splitMessage(event.Message)
		if !ok {
			continue
		}

		result := correlationResult{}
		if len(payload) > MaxPayloadBytes {
			result.err = ErrTruncated{Received: len(payload), Cap: MaxPayloadBytes}
			slog.Warn("dom correlation payload truncated", "module", "browser.dom", "op_id", id, "received", len(payload), "cap", MaxPayloadBytes)
		} else {
			result.payload = append(json.RawMessage(nil), payload...)
			slog.Debug("dom correlation received", "module", "browser.dom", "op_id", id, "bytes", len(payload))
		}
		c.deliver(id, result)
	}

	c.mu.Lock()
	if c.closed == nil {
		c.closed = errConsoleDone
	}
	waiters := make([]chan correlationResult, 0, len(c.pending))
	for _, ch := range c.pending {
		waiters = append(waiters, ch)
	}
	c.mu.Unlock()
	for _, ch := range waiters {
		select {
		case ch <- correlationResult{err: errConsoleDone}:
		default:
		}
	}
}

func (c *Correlator) removePending(id string, ch chan correlationResult) {
	c.mu.Lock()
	if current, exists := c.pending[id]; exists && current == ch {
		delete(c.pending, id)
	}
	c.mu.Unlock()
}

func (c *Correlator) deliver(id string, result correlationResult) {
	c.mu.Lock()
	ch, waiting := c.pending[id]
	if waiting {
		// Keep the reservation until Await consumes the result. This covers a
		// synchronous evaluator that emits before its caller reaches Await.
		select {
		case ch <- result:
		default:
		}
	} else if len(c.buffered) < maxBufferedResults {
		c.buffered[id] = result
	}
	c.mu.Unlock()
}

func splitMessage(message string) (id string, payload []byte, ok bool) {
	if !strings.HasPrefix(message, Marker) {
		return "", nil, false
	}
	rest := message[len(Marker):]
	separator := strings.IndexByte(rest, ':')
	if separator <= 0 || separator == len(rest)-1 {
		return "", nil, false
	}
	return rest[:separator], []byte(rest[separator+1:]), true
}
