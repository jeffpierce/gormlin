package mcpclient

import (
	"bytes"
	"io"
	"strings"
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
	wire    *callWire
	pending []byte
	out     []byte
	readErr error
	chunk   []byte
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
			b.wire.noteBody(err)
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
		end, width := bytes.Index(b.pending, []byte("\n\n")), 2
		if crlf := bytes.Index(b.pending, []byte("\r\n\r\n")); crlf >= 0 && (end < 0 || crlf < end) {
			end, width = crlf, 4
		}
		if end < 0 {
			if len(b.pending) > maxObservedFrame {
				// An event this large is passed on unobserved and unchanged.
				b.out, b.pending = append(b.out, b.pending...), nil
			}
			return
		}
		event := b.pending[:end+width]
		b.out = append(b.out, b.observeEvent(event)...)
		b.pending = b.pending[end+width:]
	}
}

// observeEvent observes one whole event and returns it, annotated when it
// carries a request the server makes of Gormlin.
func (b *eventStreamBody) observeEvent(event []byte) []byte {
	var data, other []string
	for _, line := range strings.Split(strings.TrimRight(strings.ReplaceAll(string(event), "\r\n", "\n"), "\n"), "\n") {
		if strings.HasPrefix(line, "data:") {
			data = append(data, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
		} else {
			other = append(other, line)
		}
	}
	if len(data) == 0 {
		return event
	}
	frame := []byte(strings.Join(data, "\n"))
	b.observer.inboundOn(frame, b.owner)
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
