package mcpclient

import (
	"encoding/json"
	"errors"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
)

// rpcAnswer is a JSON-RPC error object as the server wrote it on the wire,
// for one of Gormlin's requests. Its presence is the provenance: the SDK also
// makes JSON-RPC errors of its own (ErrRejected -32005 and others) whose codes
// can be the same numbers a server sends, so a code alone cannot say who
// spoke.
type rpcAnswer struct {
	Code    int64           `json:"code"`
	Message string          `json:"message"`
	Data    json.RawMessage `json:"data,omitempty"`
	// uncorrelated: the answer named no request (id null). It is still the
	// server's answer to the HTTP request it came on, but it does not say
	// which call it refused, so nothing is done on its strength.
	uncorrelated bool
	// malformed: the reply carried a result as well as the error, which
	// JSON-RPC forbids. The SDK returns the error, so the call failed, but
	// what the server meant is not known: it is the cause, never acted on.
	malformed bool
}

// resultAndError reports whether a JSON-RPC reply names both a result and an
// error, by the presence of each member, whatever its value (null included).
func resultAndError(frame []byte) bool {
	var fields map[string]json.RawMessage
	if json.Unmarshal(frame, &fields) != nil {
		return false
	}
	_, result := fields["result"]
	_, failure := fields["error"]
	return result && failure
}

// noteAnswer keeps the server's error answer to a call's request, matched by
// request id to the call's progress token. An answer to no call of Gormlin's
// is not kept.
func (o *rawObserver) noteAnswer(key string, answer rpcAnswer) {
	o.mu.Lock()
	defer o.mu.Unlock()
	token, ok := o.requestTokens[key]
	if !ok {
		return
	}
	delete(o.requestTokens, key)
	o.answers[token] = answer
}

// takeAnswer returns and forgets the server's error answer for a call round.
func (o *rawObserver) takeAnswer(token string) *rpcAnswer {
	o.mu.Lock()
	defer o.mu.Unlock()
	answer, ok := o.answers[token]
	if !ok {
		return nil
	}
	delete(o.answers, token)
	return &answer
}

// statusAnswer reads the body of a non-2xx HTTP answer to the request with id
// sentID. Only a JSON-RPC error counts, and only as that request's answer.
//
// An answer naming the request is kept only when it is a JSON-RPC message the
// SDK itself reads as an error (go-sdk v1.8.0 mcp/streamable.go checkResponse:
// jsonrpc.DecodeMessage, a *Response with an Error), so nothing is acted on
// that the call was never refused with. One naming no request (id null) is a
// valid JSON-RPC error the SDK does not decode; it is kept marked
// uncorrelated, as the server's words for the cause and never acted on. One
// naming another id is ignored: it can neither stand in for another call's
// answer nor clear that call's place.
func (o *rawObserver) statusAnswer(body []byte, sentID string) {
	if sentID == "" {
		return
	}
	if msg, err := jsonrpc.DecodeMessage(body); err == nil {
		response, ok := msg.(*jsonrpc.Response)
		var wireErr *jsonrpc.Error
		if !ok || !errors.As(response.Error, &wireErr) || responseIDKey(response.ID) != sentID {
			// A refused request has no result: a result in a non-2xx body is
			// never taken as the call's, whatever id it names.
			return
		}
		o.noteAnswer(sentID, rpcAnswer{Code: wireErr.Code, Message: wireErr.Message, Data: wireErr.Data, malformed: resultAndError(body)})
		return
	}
	if answer, ok := nullIDError(body); ok {
		answer.uncorrelated = true
		o.noteAnswer(sentID, answer)
	}
}

// nullIDError reads a JSON-RPC 2.0 error response whose id is null: the form
// JSON-RPC gives an error for a request whose id could not be read.
func nullIDError(body []byte) (rpcAnswer, bool) {
	var fields map[string]json.RawMessage
	var answer rpcAnswer
	if json.Unmarshal(body, &fields) != nil || string(fields["jsonrpc"]) != `"2.0"` || string(fields["id"]) != "null" ||
		fields["method"] != nil || fields["result"] != nil || json.Unmarshal(fields["error"], &answer) != nil ||
		string(fields["error"]) == "null" {
		return rpcAnswer{}, false
	}
	return answer, true
}

// responseIDKey is a decoded response id in the form idKey gives a request's.
func responseIDKey(id jsonrpc.ID) string {
	raw, err := json.Marshal(id.Raw())
	if err != nil || !id.IsValid() {
		return ""
	}
	return idKey(raw)
}
