package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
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
	// answers: a JSON-RPC error the server sent for a call, by progress token
	// (call_cause.go reads it as the server's own answer).
	answers      map[string]rpcAnswer
	invalidated  bool
	authStatus   int
	authObserved time.Time
	// authRefusals counts the 401 and 403 answers observed (authentication.go).
	authRefusals uint64
	// orders keeps the written field order of question frames (elicit_order.go).
	orders    map[string][]string
	orderKeys []string
	// relations, deliveries: observer_relation.go.
	relations    map[string]string
	relationKeys []string
	deliveries   map[string]chan struct{}
	// listen follows resource subscriptions/listen requests (listen_watch.go).
	listen listenWatch
	// moved pushes mcp.status when an HTTP answer flips the server in or out of auth_required (status_push.go).
	moved moveFn
}

func newRawObserver() *rawObserver {
	return &rawObserver{requestTokens: map[string]string{}, results: map[string]json.RawMessage{}, answers: map[string]rpcAnswer{}}
}
func (o *rawObserver) take(token string) (json.RawMessage, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	raw, ok := o.results[token]
	delete(o.results, token)
	delete(o.answers, token) // an error answer not read by takeAnswer is not kept
	for id, pending := range o.requestTokens {
		if pending == token {
			delete(o.requestTokens, id)
		}
	}
	return append(json.RawMessage(nil), raw...), ok
}

func (o *rawObserver) outbound(frame []byte) {
	o.listen.noteOutbound(frame)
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

func (o *rawObserver) inbound(frame []byte) { o.inboundOn(frame, "") }

// inboundOn observes one incoming frame; owner is the progress token of the
// call whose HTTP response carried it, empty when none did.
func (o *rawObserver) inboundOn(frame []byte, owner string) {
	o.listen.noteInbound(frame)
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params json.RawMessage `json:"params"`
		Result json.RawMessage `json:"result"`
		Error  *rpcAnswer      `json:"error"`
	}
	if json.Unmarshal(frame, &message) != nil || len(message.ID) == 0 {
		return
	}
	if _, err := jsonrpc.DecodeMessage(frame); err != nil {
		// The SDK rejects this frame (mcp/streamable.go DecodeMessage), so it
		// never reaches a call: not a result, an answer or a request.
		return
	}
	if serverRequestMethods[message.Method] {
		o.noteServerRequest(message.ID, owner)
		if message.Method == "elicitation/create" {
			o.noteElicitation(message.Params)
		}
		return
	}
	if message.Error != nil {
		// The SDK returns the error, so a result beside it is never the
		// call's: the reply is kept as a malformed answer (rpcAnswer).
		answer := *message.Error
		answer.malformed = resultAndError(frame)
		o.noteAnswer(idKey(message.ID), answer)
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
	frame, encodeErr := jsonrpc.EncodeMessage(message)
	if encodeErr == nil {
		c.observer.outbound(frame)
	}
	err := c.Connection.Write(ctx, message)
	if err == nil && encodeErr == nil {
		c.observer.delivered(frame)
	}
	return err
}
func (c *observedConnection) Read(ctx context.Context) (jsonrpc.Message, error) {
	message, err := c.Connection.Read(ctx)
	if err == nil {
		if frame, encodeErr := jsonrpc.EncodeMessage(message); encodeErr == nil {
			c.observer.inbound(frame)
		}
		message = annotateMessage(message, c.observer)
	}
	return message, err
}

// observedBody observes a JSON (not event-stream) response body: its one
// message is a response, never a request of the server's.
type observedBody struct {
	io.ReadCloser
	observer *rawObserver
	// answersRequest: a non-2xx answer, read only as the answer to onlyFor,
	// the id of the request it answers ("" for none).
	answersRequest bool
	onlyFor        string
	buf            []byte
	oversized      bool
	once           sync.Once
}

func (b *observedBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if n > 0 && !b.oversized {
		if len(b.buf)+n <= maxObservedFrame {
			b.buf = append(b.buf, p[:n]...)
		} else {
			b.buf = nil
			b.oversized = true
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
		switch {
		case b.oversized || len(b.buf) == 0:
		case b.answersRequest:
			b.observer.statusAnswer(b.buf, b.onlyFor)
		default:
			b.observer.inbound(b.buf)
		}
	})
}
