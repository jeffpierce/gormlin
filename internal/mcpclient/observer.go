package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"strings"
	"sync"
	"time"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type rawObserver struct {
	mu            sync.Mutex
	log           *slog.Logger
	requestTokens map[string]string
	results       map[string]json.RawMessage
	invalidated   bool
	authStatus    int
	authObserved  time.Time
	// orders keeps the written field order of question frames (elicit_order.go).
	orders    map[string][]string
	orderKeys []string
}

func newRawObserver() *rawObserver {
	return &rawObserver{requestTokens: map[string]string{}, results: map[string]json.RawMessage{}}
}
func (o *rawObserver) take(token string) (json.RawMessage, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	raw, ok := o.results[token]
	delete(o.results, token)
	for id, pending := range o.requestTokens {
		if pending == token {
			delete(o.requestTokens, id)
		}
	}
	return append(json.RawMessage(nil), raw...), ok
}

func (o *rawObserver) outbound(frame []byte) {
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Meta struct {
				ProgressToken json.RawMessage `json:"progressToken"`
			} `json:"_meta"`
		} `json:"params"`
	}
	if json.Unmarshal(frame, &message) != nil || len(message.ID) == 0 || len(message.Params.Meta.ProgressToken) == 0 {
		return
	}
	var token string
	if json.Unmarshal(message.Params.Meta.ProgressToken, &token) != nil || token == "" {
		return
	}
	o.mu.Lock()
	o.requestTokens[idKey(message.ID)] = token
	o.mu.Unlock()
}

func (o *rawObserver) inbound(frame []byte) {
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
	}
	if json.Unmarshal(frame, &message) != nil || len(message.ID) == 0 {
		return
	}
	if message.Method == "elicitation/create" {
		o.noteElicitation(message.Params)
		return
	}
	if len(message.Result) == 0 {
		return
	}
	key := idKey(message.ID)
	o.mu.Lock()
	defer o.mu.Unlock()
	token, ok := o.requestTokens[key]
	if !ok {
		return
	}
	delete(o.requestTokens, key)
	o.results[token] = append(json.RawMessage(nil), message.Result...)
}

func idKey(raw json.RawMessage) string {
	var compact bytes.Buffer
	if json.Compact(&compact, raw) == nil {
		return compact.String()
	}
	return string(raw)
}

type observedTransport struct {
	inner    mcp.Transport
	observer *rawObserver
}

func (t *observedTransport) Connect(ctx context.Context) (mcp.Connection, error) {
	conn, err := t.inner.Connect(ctx)
	if err != nil {
		return nil, err
	}
	return &observedConnection{Connection: conn, observer: t.observer}, nil
}

type observedConnection struct {
	mcp.Connection
	observer *rawObserver
}

func (c *observedConnection) Write(ctx context.Context, message jsonrpc.Message) error {
	if frame, err := jsonrpc.EncodeMessage(message); err == nil {
		c.observer.outbound(frame)
	}
	return c.Connection.Write(ctx, message)
}
func (c *observedConnection) Read(ctx context.Context) (jsonrpc.Message, error) {
	message, err := c.Connection.Read(ctx)
	if err == nil {
		if frame, encodeErr := jsonrpc.EncodeMessage(message); encodeErr == nil {
			c.observer.inbound(frame)
		}
	}
	return message, err
}

func parseSSEFrames(data []byte, accept func([]byte), pending *[]byte) {
	*pending = append(*pending, data...)
	for {
		end := bytes.Index(*pending, []byte("\n\n"))
		width := 2
		if end < 0 {
			end = bytes.Index(*pending, []byte("\r\n\r\n"))
			width = 4
		}
		if end < 0 {
			if len(*pending) > maxObservedFrame {
				*pending = (*pending)[:0]
			}
			return
		}
		frame := append([]byte(nil), (*pending)[:end]...)
		*pending = append((*pending)[:0], (*pending)[end+width:]...)
		var lines []string
		for _, line := range strings.Split(strings.ReplaceAll(string(frame), "\r\n", "\n"), "\n") {
			if strings.HasPrefix(line, "data:") {
				lines = append(lines, strings.TrimSpace(strings.TrimPrefix(line, "data:")))
			}
		}
		if len(lines) > 0 {
			accept([]byte(strings.Join(lines, "\n")))
		}
	}
}

type observedBody struct {
	io.ReadCloser
	observer    *rawObserver
	eventStream bool
	buf         []byte
	pending     []byte
	oversized   bool
	once        sync.Once
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 {
		chunk := p[:n]
		if b.eventStream {
			parseSSEFrames(chunk, b.observer.inbound, &b.pending)
		} else if !b.oversized {
			if len(b.buf)+n <= maxObservedFrame {
				b.buf = append(b.buf, chunk...)
			} else {
				b.buf = nil
				b.oversized = true
			}
		}
	}
	if err == io.EOF {
		b.finish()
	}
	return n, err
}
func (b *observedBody) Close() error { b.finish(); return b.ReadCloser.Close() }
func (b *observedBody) finish() {
	b.once.Do(func() {
		if !b.eventStream && !b.oversized && len(b.buf) > 0 {
			b.observer.inbound(b.buf)
		}
	})
}
