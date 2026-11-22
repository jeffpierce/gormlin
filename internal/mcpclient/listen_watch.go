package mcpclient

import (
	"bytes"
	"encoding/json"
	"fmt"
	"io"
	"sync"
	"sync/atomic"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// listenWatch follows the subscriptions/listen requests that carry resource
// subscriptions, so their end is observed. The SDK sends such a request
// without awaiting its answer (mcp/transport.go callSubscriptionsListen), and
// its streamable client drops a call stream that ends without an event id
// (mcp/streamable.go handleSSE), so neither a refusal nor an ended listen
// reaches the SDK's caller. Here: a JSON-RPC answer to the listen (any
// transport), an HTTP refusal or failure of its POST, and the end of its
// event stream (HTTP) are each reported once to the session's hook.
type listenWatch struct {
	mu      sync.Mutex
	open    map[string]listenAsk // JSON-RPC id -> ask
	tracked atomic.Int32
	hook    func(uris []string, began time.Time, cause string)
}

type listenAsk struct {
	id    string
	uris  []string
	began time.Time
}

const (
	maxTrackedListens = 256
	// An answer to a listen is a bare result or error; a larger frame is
	// something else and is not parsed again here.
	maxListenAnswerBytes = 4096
)

func listenAskOf(frame []byte) (listenAsk, bool) {
	if !bytes.Contains(frame, []byte("subscriptions/listen")) {
		return listenAsk{}, false
	}
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Params struct {
			Notifications struct {
				ResourceSubscriptions []string `json:"resourceSubscriptions"`
			} `json:"notifications"`
		} `json:"params"`
	}
	if json.Unmarshal(frame, &message) != nil || message.Method != "subscriptions/listen" || len(message.ID) == 0 ||
		len(message.Params.Notifications.ResourceSubscriptions) == 0 {
		return listenAsk{}, false
	}
	return listenAsk{id: idKey(message.ID), uris: message.Params.Notifications.ResourceSubscriptions, began: time.Now()}, true
}

func (w *listenWatch) setHook(hook func(uris []string, began time.Time, cause string)) {
	w.mu.Lock()
	w.hook = hook
	w.mu.Unlock()
}

// noteOutbound records a listen request as it is sent.
func (w *listenWatch) noteOutbound(frame []byte) {
	ask, ok := listenAskOf(frame)
	if !ok {
		return
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.open == nil {
		w.open = map[string]listenAsk{}
	}
	if _, seen := w.open[ask.id]; !seen && len(w.open) < maxTrackedListens {
		w.open[ask.id] = ask
		w.tracked.Store(int32(len(w.open)))
	}
}

// noteInbound reports a JSON-RPC answer to a tracked listen: a result means
// the server ended it, an error that it refused it.
func (w *listenWatch) noteInbound(frame []byte) {
	if w.tracked.Load() == 0 || len(frame) > maxListenAnswerBytes {
		return
	}
	var message struct {
		ID     json.RawMessage `json:"id"`
		Method string          `json:"method"`
		Error  *struct {
			Code int64 `json:"code"`
		} `json:"error"`
	}
	if json.Unmarshal(frame, &message) != nil || len(message.ID) == 0 || message.Method != "" {
		return
	}
	cause := seam.MCPSubscriptionCauseListenEnded
	if message.Error != nil {
		cause = fmt.Sprintf("listen_refused: jsonrpc_error_%d", message.Error.Code)
	}
	w.finish(idKey(message.ID), cause)
}

// finish reports one tracked listen once; later reports of it are ignored.
func (w *listenWatch) finish(id, cause string) {
	w.mu.Lock()
	ask, ok := w.open[id]
	delete(w.open, id)
	w.tracked.Store(int32(len(w.open)))
	hook := w.hook
	w.mu.Unlock()
	if ok && hook != nil {
		hook(ask.uris, ask.began, cause)
	}
}

// httpAnswered is what the HTTP transport saw of a listen's POST. A refusal or
// failure finishes the listen; otherwise its event stream is watched to its end.
func (w *listenWatch) httpAnswered(ask listenAsk, status int, err error, body io.ReadCloser) io.ReadCloser {
	switch {
	case err != nil:
		w.finish(ask.id, "listen_refused: "+safeCause(err))
	case status >= 400:
		w.finish(ask.id, fmt.Sprintf("listen_refused: http_%d", status))
	case body != nil:
		return &listenBody{ReadCloser: body, end: func() { w.finish(ask.id, seam.MCPSubscriptionCauseListenEnded) }}
	}
	return body
}

// listenBody reports the end of a listen's event stream: the server closed
// it, the connection broke, or the client let it go (Unsubscribe or Close,
// whose record is already gone, so nothing changes).
type listenBody struct {
	io.ReadCloser
	once sync.Once
	end  func()
}

func (b *listenBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if err != nil {
		b.once.Do(b.end)
	}
	return n, err
}

func (b *listenBody) Close() error {
	b.once.Do(b.end)
	return b.ReadCloser.Close()
}
