package mcpclient

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"strings"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// eventStreamBody passes an HTTP event stream to the SDK one whole event at a
// time. Each event's JSON-RPC message is observed, and a request the server
// makes of Gormlin is annotated with its id and the call whose response
// stream carried it (annotate.go) before the SDK decodes it. The SDK's own
// connection is left unwrapped: it keeps hooks a wrapper would hide.
type eventStreamBody struct {
	io.ReadCloser
	observer *rawObserver
	// owner is the progress token of the request this body answers.
	owner string
	// wire records a broken stream for the call that owns it (callWire).
	wire *callWire
	// sentID is the id of the request this stream answers ("" for none);
	// replied is set once its response arrives, and unobserved when an event
	// too large to read passed through, which could have been that response.
	sentID              string
	replied, unobserved bool
	// stopped: the SDK reads nothing more of this stream as messages (it
	// failed the connection on an event it rejects, or it has the response
	// it was waiting for), so nothing more is observed.
	stopped bool
	// rejected: the event that stopped it was one the SDK rejects; tooLarge
	// when it was rejected for its size.
	rejected, tooLarge bool
	pending            []byte
	out                []byte
	readErr            error
	chunk              []byte
}

func (b *eventStreamBody) Read(p []byte) (int, error) {
	for len(b.out) == 0 && b.readErr == nil {
		if b.chunk == nil {
			b.chunk = make([]byte, 32<<10)
		}
		n, err := b.ReadCloser.Read(b.chunk)
		b.pending = append(b.pending, b.chunk[:n]...)
		b.emitWholeEvents()
		if err != nil {
			b.readErr = err
			if errors.Is(err, io.EOF) && len(b.pending) > 0 && !b.stopped {
				// The SDK yields an event the stream ends in, blank line or not
				// (go-sdk v1.8.0 mcp/event.go: yieldEvent at EOF), unless it is
				// over the size it reads.
				if !b.oversized(len(b.pending)) {
					b.out, b.pending = append(b.out, b.observeEvent(b.pending)...), nil
				}
			}
			b.wire.noteBody(b.streamEnd(err))
			b.out, b.pending = append(b.out, b.pending...), nil
		}
	}
	n := copy(p, b.out)
	b.out = b.out[n:]
	if len(b.out) == 0 && b.readErr != nil {
		return n, b.readErr
	}
	return n, nil
}

func (b *eventStreamBody) emitWholeEvents() {
	for {
		if b.stopped {
			b.out, b.pending = append(b.out, b.pending...), nil
			return
		}
		end := eventEnd(b.pending)
		if end < 0 {
			b.oversized(len(b.pending))
			return
		}
		if b.oversized(end) {
			return
		}
		event := b.pending[:end]
		b.out = append(b.out, b.observeEvent(event)...)
		b.pending = b.pending[end:]
	}
}

// oversized reports whether an event of size bytes, counted as the SDK counts
// them (every line it reads for the event, line ends and the empty line that
// ends it included: go-sdk v1.8.0 mcp/event.go scanEventsLimited), is over
// the limit Gormlin gives the SDK (connect.go MaxEventSize). The SDK fails the
// connection on such an event before reading any of it, so it is checked
// before the event is observed: it and the rest of the stream pass through
// unobserved and unchanged, and the stream ends rejected.
func (b *eventStreamBody) oversized(size int) bool {
	if size <= maxObservedFrame {
		return false
	}
	b.out, b.pending = append(b.out, b.pending...), nil
	b.unobserved, b.stopped, b.rejected, b.tooLarge = true, true, true, true
	b.wire.noteBody(errStreamEventTooLarge)
	return true
}

// reject marks the stream stopped on an event the SDK rejects, and records it
// for the call before the SDK is handed the event: the SDK fails the call on
// it at once, before this body sees the stream end.
func (b *eventStreamBody) reject() {
	b.stopped, b.rejected = true, true
	b.wire.noteBody(errStreamEventRejected)
}

// eventEnd is the length of the first whole event in buf, through the empty
// line that ends it, or -1. Lines are read as the SDK reads them (go-sdk
// v1.8.0 mcp/event.go scanEventsLimited): split at "\n", with trailing "\r"
// and "\n" trimmed, so "\n\r\n" ends an event as "\n\n" does.
func eventEnd(buf []byte) int {
	for start := 0; ; {
		nl := bytes.IndexByte(buf[start:], '\n')
		if nl < 0 {
			return -1
		}
		line := bytes.TrimRight(buf[start:start+nl], "\r")
		start += nl + 1
		if len(line) == 0 {
			return start
		}
	}
}

// observeEvent observes one whole event and returns it, annotated when it
// carries a request the server makes of Gormlin.
//
// Only an event the SDK reads is observed: one with data, named "message" or
// not named at all (go-sdk v1.8.0 mcp/streamable.go processStream skips any
// other). A frame in an event the SDK skips never reaches the call, so it can
// be neither the call's result nor its answer. An event the SDK rejects, a
// line with no ":" or data that is not a JSON-RPC message, fails the
// connection there (mcp/event.go errMalformedEvent, processStream's
// DecodeMessage), so it and every later event go unobserved.
func (b *eventStreamBody) observeEvent(event []byte) []byte {
	var data, other []string
	name := ""
	for _, line := range strings.Split(string(event), "\n") {
		line = strings.TrimRight(line, "\r")
		if line == "" {
			continue
		}
		field, value, found := strings.Cut(line, ":")
		if !found {
			b.reject()
			return event
		}
		switch field {
		case "data":
			data = append(data, strings.TrimSpace(value))
		case "event":
			name = strings.TrimSpace(value)
		}
		if field != "data" {
			other = append(other, line)
		}
	}
	frame := []byte(strings.Join(data, "\n"))
	if len(frame) == 0 || (name != "" && name != "message") {
		return event
	}
	if _, err := jsonrpc.DecodeMessage(frame); err != nil {
		b.reject()
		return event
	}
	b.observer.inboundOn(frame, b.owner)
	if b.sentID != "" && !b.replied {
		// The SDK stops reading once the response it waits for arrives.
		b.replied = responseTo(frame, b.sentID)
		b.stopped = b.replied
	}
	annotated, ok := annotateFrame(frame, b.observer)
	if !ok {
		return event
	}
	var rebuilt strings.Builder
	for _, line := range other {
		rebuilt.WriteString(line + "\n")
	}
	rebuilt.WriteString("data: " + string(annotated) + "\n\n")
	return []byte(rebuilt.String())
}

// errStreamEndedEarly is a response stream that ended cleanly before the
// response it was opened for: the reply is incomplete, whatever the SDK then
// reports (it flattens the read error with %v).
var errStreamEndedEarly = fmt.Errorf("MCP event stream ended before its response: %w", io.ErrUnexpectedEOF)

// errStreamEventRejected is a response stream that sent an event the SDK
// rejects (a line with no ":", data that is not a JSON-RPC message): the SDK
// fails the connection there, so the stream's own fault is the cause.
var errStreamEventRejected = errors.New("MCP event stream sent an event the SDK rejects")

// errStreamEventTooLarge is an event rejected for its size alone.
var errStreamEventTooLarge = fmt.Errorf("%w: an event over %d bytes", errStreamEventRejected, maxObservedFrame)

// streamEnd is the body error to record when the stream stops: a clean end
// before the response is an incomplete reply, typed as one.
func (b *eventStreamBody) streamEnd(err error) error {
	if b.tooLarge {
		return errStreamEventTooLarge
	}
	if b.rejected {
		return errStreamEventRejected
	}
	if errors.Is(err, io.EOF) && b.sentID != "" && !b.replied && !b.unobserved {
		return errStreamEndedEarly
	}
	return err
}

// responseTo reports whether frame is the JSON-RPC response to request id.
func responseTo(frame []byte, id string) bool {
	var message struct {
		ID     json.RawMessage  `json:"id"`
		Method string           `json:"method"`
		Result json.RawMessage  `json:"result"`
		Error  *json.RawMessage `json:"error"`
	}
	if json.Unmarshal(frame, &message) != nil || message.Method != "" || len(message.ID) == 0 {
		return false
	}
	return idKey(message.ID) == id && (len(message.Result) > 0 || message.Error != nil)
}
