package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"slices"
	"sync"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
)

// callWire is what the HTTP transport saw while one round of a tool call was
// on the wire: the response status, the error the round trip itself returned,
// a read error on the response body, and an answer that was not for this
// request. It is filled where each failure happens (transport_http.go,
// sse_body.go) so the call's cause is typed from evidence, never re-read from
// the SDK's error text, which flattens most of these with %v.
//
// It rides in the round's context: the SDK hands that context to the HTTP
// request it builds for the call (http.NewRequestWithContext), the same path
// authentication observation uses (authentication.go).
type callWire struct {
	mu sync.Mutex
	// status is the call's own POST answer; accepted is set once it was 2xx,
	// so the server has the request. resumeStatus is the answer to a GET the
	// SDK sent to resume the call's broken event stream: it never replaces
	// the POST's, since a rejected resume does not undo a delivered call.
	status       int
	accepted     bool
	resumeStatus int
	transportErr error
	bodyErr      error
	mismatch     *answerMismatch
	// sessionIDs are the Mcp-Session-Id values the round's requests and
	// answers carried, kept to scrub them from what the call records: an
	// answer may name a session id the SDK never stored.
	sessionIDs []string
}

// maxWireSessionIDs bounds the session ids one round keeps.
const maxWireSessionIDs = 4

type callWireKey struct{}

func observeCallWire(ctx context.Context) (context.Context, *callWire) {
	w := &callWire{}
	return context.WithValue(ctx, callWireKey{}, w), w
}

func callWireFrom(ctx context.Context) *callWire {
	if ctx == nil {
		return nil
	}
	w, _ := ctx.Value(callWireKey{}).(*callWire)
	return w
}

// noteStatus records an HTTP answer. A GET in a call's round is the SDK
// resuming its event stream (go-sdk handleSSE reconnects with the call's own
// context); its status is kept apart from the call's POST.
func (w *callWire) noteStatus(method string, status int) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if method == http.MethodGet {
		w.resumeStatus = status
		return
	}
	w.status = status
	if status >= 200 && status < 300 {
		w.accepted = true
	}
}

// noteSessionIDs keeps each new non-empty session id, bounded.
func (w *callWire) noteSessionIDs(ids ...string) {
	if w == nil {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for _, id := range ids {
		if id != "" && !slices.Contains(w.sessionIDs, id) && len(w.sessionIDs) < maxWireSessionIDs {
			w.sessionIDs = append(w.sessionIDs, id)
		}
	}
}

// noteTransport keeps the first round-trip error; a retry's later error does
// not hide the first cause.
func (w *callWire) noteTransport(err error) {
	if w == nil || err == nil {
		return
	}
	w.mu.Lock()
	if w.transportErr == nil {
		w.transportErr = err
	}
	w.mu.Unlock()
}

func (w *callWire) noteBody(err error) {
	if w == nil || err == nil {
		return
	}
	w.mu.Lock()
	if w.bodyErr == nil {
		w.bodyErr = err
	}
	w.mu.Unlock()
}

func (w *callWire) noteMismatch(m *answerMismatch) {
	if w == nil || m == nil {
		return
	}
	w.mu.Lock()
	if w.mismatch == nil {
		w.mismatch = m
	}
	w.mu.Unlock()
}

// wireSnapshot is a copy of callWire taken after the round returned.
type wireSnapshot struct {
	status       int
	accepted     bool
	resumeStatus int
	transportErr error
	bodyErr      error
	mismatch     *answerMismatch
	sessionIDs   []string
	// answer is the server's own JSON-RPC error, read off the wire for this
	// round (rawObserver); set by sendRound, not by the transport.
	answer *rpcAnswer
}

// failed reports whether the round's own HTTP exchange shows why it ended:
// a transport or body error, a refused answer or resume, or the server's
// JSON-RPC error.
func (w wireSnapshot) failed() bool {
	refused := func(status int) bool { return status != 0 && (status < 200 || status >= 300) }
	return w.transportErr != nil || (w.bodyErr != nil && !errors.Is(w.bodyErr, io.EOF)) || w.mismatch != nil ||
		w.answer != nil || refused(w.status) || refused(w.resumeStatus)
}

func (w *callWire) snapshot() wireSnapshot {
	if w == nil {
		return wireSnapshot{}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return wireSnapshot{status: w.status, accepted: w.accepted, resumeStatus: w.resumeStatus, transportErr: w.transportErr,
		bodyErr: w.bodyErr, mismatch: w.mismatch, sessionIDs: slices.Clone(w.sessionIDs)}
}

// answerMismatch is a JSON (not event-stream) HTTP answer to a request whose
// JSON-RPC id is not the request's own: another id, or null. The streamable
// HTTP transport says a JSON answer to a POSTed request is that request's
// response, so this one can never be matched and, left to the SDK, the call
// would wait until its context ends: the SDK queues the message and its
// connection drops a response with an id nobody is waiting for.
type answerMismatch struct {
	sentID     string
	answeredID string
	status     int
	rpcCode    int64 // 0 when the answer was a result, not an error
	rpcMessage string
}

func (m *answerMismatch) Error() string {
	if m.rpcCode != 0 {
		return fmt.Sprintf("MCP server answered request %s with id %s (JSON-RPC error %d)", m.sentID, m.answeredID, m.rpcCode)
	}
	return fmt.Sprintf("MCP server answered request %s with id %s", m.sentID, m.answeredID)
}

// requestIDOf returns the id of a JSON-RPC request frame, or "" for a
// notification, a response, a batch or anything unreadable.
func requestIDOf(frame []byte) string {
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
	}
	if json.Unmarshal(frame, &message) != nil || message.Method == "" || len(message.ID) == 0 || string(message.ID) == "null" {
		return ""
	}
	return idKey(message.ID)
}

// mismatchedAnswer checks one JSON answer body against the request id it
// answers. It returns nil when the body is that request's response, is not a
// single JSON-RPC response, or cannot be read: only an answer that provably
// belongs to no one is refused.
//
// sessionIDs are the session ids the exchange carried (the request's and the
// answer's Mcp-Session-Id): both are scrubbed from the ids and the message
// before anything is clipped, since a clipped id no longer matches its scrub.
func mismatchedAnswer(sentID string, status int, body []byte, sessionIDs ...string) *answerMismatch {
	if sentID == "" {
		return nil
	}
	var message struct {
		ID     json.RawMessage  `json:"id"`
		Result json.RawMessage  `json:"result"`
		Error  *json.RawMessage `json:"error"`
	}
	if json.Unmarshal(body, &message) != nil || (len(message.Result) == 0 && message.Error == nil) {
		return nil
	}
	answered := "null"
	if len(message.ID) > 0 {
		answered = idKey(message.ID)
	}
	if answered == sentID {
		return nil
	}
	m := &answerMismatch{sentID: boundID(sentID, sessionIDs), answeredID: boundID(answered, sessionIDs), status: status}
	if message.Error != nil {
		var rpc struct {
			Code    int64  `json:"code"`
			Message string `json:"message"`
		}
		if json.Unmarshal(*message.Error, &rpc) == nil {
			m.rpcCode, m.rpcMessage = rpc.Code, scrubSessionIDs(rpc.Message, sessionIDs)
		}
	}
	return m
}

// boundID keeps a server-chosen id short enough for an event field. Session
// ids are scrubbed and credentials redacted first: cutting first could leave
// a fragment no scrub or pattern matches.
func boundID(id string, sessionIDs []string) string {
	const maxID = 64
	id, _ = diag.RedactText(scrubSessionIDs(id, sessionIDs))
	if len(id) <= maxID {
		return id
	}
	cut := maxID
	for cut > 0 && !utf8.RuneStart(id[cut]) {
		cut--
	}
	return id[:cut] + "…"
}

// scrubSessionIDs scrubs each known session id from text; with none known it
// still removes any value written after a session-id key.
func scrubSessionIDs(text string, sessionIDs []string) string {
	text = scrubSessionID(text, "")
	for _, id := range sessionIDs {
		text = scrubSessionID(text, id)
	}
	return text
}
