package mcpclient

import (
	"bytes"
	"io"
	"net/http"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// sessionIDHeader carries the MCP session id on streamable HTTP.
const sessionIDHeader = "Mcp-Session-Id"

type observedRoundTripper struct {
	base     http.RoundTripper
	observer *rawObserver
	config   seam.MCPServerConfig
	boundary *httpOriginBoundary
}

func (t *observedRoundTripper) RoundTrip(request *http.Request) (*http.Response, error) {
	wire := callWireFrom(request.Context())
	// Check before resolving credentials, observing the body, or dialing. SSE
	// advertised endpoints and SDK retries need this check even without redirects.
	if err := t.boundary.check(request); err != nil {
		if request.Body != nil {
			_ = request.Body.Close()
		}
		wire.noteTransport(err)
		return nil, err
	}
	copyRequest := request.Clone(request.Context())
	if isSingleApprovedSend(copyRequest.Context()) {
		copyRequest.GetBody = nil
	}
	copyRequest.Header = request.Header.Clone()
	for name, values := range resolveHeaders(t.config) {
		for _, value := range values {
			copyRequest.Header.Set(name, value)
		}
	}
	// The session id the server is sent is the one after configured header
	// overrides; the SDK's own is kept too.
	wire.noteSessionIDs(request.Header.Get(sessionIDHeader), copyRequest.Header.Get(sessionIDHeader))
	owner := ""
	var sent []byte
	if request.Body != nil {
		prefix, err := io.ReadAll(io.LimitReader(request.Body, maxObservedFrame+1))
		if err != nil {
			_ = request.Body.Close()
			return nil, err
		}
		if len(prefix) <= maxObservedFrame {
			t.observer.outbound(prefix)
			owner, sent = progressTokenOf(prefix), prefix
		}
		copyRequest.Body = &replayedBody{Reader: io.MultiReader(bytes.NewReader(prefix), request.Body), original: request.Body}
	}
	listen, isListen := listenAskOf(sent)
	sentAfter := t.observer.refusalsSeen()
	response, err := t.base.RoundTrip(copyRequest)
	if err != nil {
		if isListen {
			t.observer.listen.httpAnswered(listen, 0, err, nil)
		}
		wire.noteTransport(err)
		return nil, err
	}
	wire.noteStatus(request.Method, response.StatusCode)
	wire.noteSessionIDs(response.Header.Get(sessionIDHeader))
	if sent != nil {
		t.observer.delivered(sent)
	}
	t.observer.observeHTTP(request.Context(), request.Method, response.StatusCode, sentAfter)
	if response.Body != nil {
		accepted := response.StatusCode >= 200 && response.StatusCode < 300
		if accepted && strings.Contains(strings.ToLower(response.Header.Get("Content-Type")), "text/event-stream") {
			// Only an accepted answer's body is an event stream to the SDK. It
			// reads any other as one JSON-RPC message (go-sdk v1.8.0
			// mcp/streamable.go checkResponse), whatever its Content-Type, so
			// that body is observed the same way, below.
			response.Body = &eventStreamBody{ReadCloser: response.Body, observer: t.observer, owner: owner, wire: wire, sentID: requestIDOf(sent)}
		} else if refused, err := refuseMismatchedAnswer(response, sent, wire, request.Header.Get(sessionIDHeader), copyRequest.Header.Get(sessionIDHeader), response.Header.Get(sessionIDHeader)); refused {
			return nil, err
		} else {
			body := &observedBody{ReadCloser: response.Body, observer: t.observer}
			if !accepted {
				// A non-2xx answer is about the request it answers: its body is
				// matched to that request, never to whatever id it names.
				body.onlyFor, body.answersRequest = requestIDOf(sent), true
			}
			response.Body = body
		}
	}
	if isListen {
		response.Body = t.observer.listen.httpAnswered(listen, response.StatusCode, nil, response.Body)
	}
	return response, nil
}

type replayedBody struct {
	io.Reader
	original io.ReadCloser
}

func (b *replayedBody) Close() error { return b.original.Close() }

// refuseMismatchedAnswer reads a JSON answer to a request and refuses it when
// its id is not the request's (wire_observation.go). Refusing it as a round
// trip error ends the call at once instead of leaving it waiting for a
// response that cannot come; the SDK reports it as rejected by transport and
// keeps the connection. The body is restored when the answer is kept.
func refuseMismatchedAnswer(response *http.Response, sent []byte, wire *callWire, sessionIDs ...string) (bool, error) {
	sentID := requestIDOf(sent)
	if sentID == "" || response.StatusCode < 200 || response.StatusCode >= 300 {
		return false, nil
	}
	body, err := io.ReadAll(io.LimitReader(response.Body, maxObservedFrame+1))
	if err != nil || len(body) > maxObservedFrame {
		// Unread or oversized: pass on what was read and the rest unchanged.
		response.Body = &replayedBody{Reader: io.MultiReader(bytes.NewReader(body), response.Body), original: response.Body}
		wire.noteBody(err)
		return false, nil
	}
	_ = response.Body.Close()
	if mismatch := mismatchedAnswer(sentID, response.StatusCode, body, sessionIDs...); mismatch != nil {
		wire.noteMismatch(mismatch)
		return true, mismatch
	}
	response.Body = io.NopCloser(bytes.NewReader(body))
	return false, nil
}
