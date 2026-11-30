package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/jsonrpc"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A server may refuse a call with error -32042 ("URL elicitation required"),
// whose data lists links the person must open first. As the protocol and the
// SDK's own handling define it (go-sdk client.go urlElicitationMiddleware):
// the person is shown each link, the client waits for the server's
// notifications/elicitation/complete for each, and then sends the call again.
// A link the person declines or dismisses ends the call with a plain cause.
const maxLinkRetries = 3

type linkWaiters struct {
	mu      sync.Mutex
	waiting map[string]chan struct{}
}

func (w *linkWaiters) register(id string) (<-chan struct{}, func()) {
	w.mu.Lock()
	defer w.mu.Unlock()
	if w.waiting == nil {
		w.waiting = map[string]chan struct{}{}
	}
	ch := make(chan struct{})
	w.waiting[id] = ch
	return ch, func() {
		w.mu.Lock()
		if w.waiting[id] == ch {
			delete(w.waiting, id)
		}
		w.mu.Unlock()
	}
}

// complete is the server's notice that a link was finished; true when a
// waiting call was told.
func (w *linkWaiters) complete(id string) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	ch, ok := w.waiting[id]
	if ok {
		close(ch)
		delete(w.waiting, id)
	}
	return ok
}

// answerLinkRequired handles a call refused with -32042. It reads only the
// server's own answer to this round's request (rawObserver, by request id),
// never the SDK's error: the SDK surfaces the JSON-RPC error in any non-2xx
// body, whatever request it names, so another call's -32042 must not send
// this person to its links or this call again. The SDK's error must say the
// same: the round ended refused with that JSON-RPC code (sdkErr), so an answer
// the SDK never read as one is not acted on. handled is false for anything
// else; failure, when set, is the plain sentence the call ends with.
func (s *runtimeSession) answerLinkRequired(ctx context.Context, call *trackedCall, refusal *rpcAnswer, sdkErr error) (handled bool, failure error, cause string) {
	var said *jsonrpc.Error
	if refusal == nil || refusal.uncorrelated || refusal.malformed || refusal.Code != mcp.CodeURLElicitationRequired ||
		!errors.As(sdkErr, &said) || said.Code != refusal.Code {
		return false, nil, ""
	}
	var data struct {
		Elicitations []*mcp.ElicitParams `json:"elicitations"`
	}
	unreadable := errors.New("The server asked for a link to be opened before this call, but sent none Gormlin can show.")
	if json.Unmarshal(refusal.Data, &data) != nil || len(data.Elicitations) == 0 {
		return true, unreadable, "link_required_unreadable"
	}
	waits := make([]<-chan struct{}, 0, len(data.Elicitations))
	for _, link := range data.Elicitations {
		if link == nil || link.ElicitationID == "" || elicitationMode(link) != "url" {
			return true, unreadable, "link_required_unreadable"
		}
		// Registered before the person is asked, so a quick notice is not missed.
		done, forget := s.requests.links.register(link.ElicitationID)
		defer forget()
		waits = append(waits, done)
	}
	corr := forCall(call)
	for _, link := range data.Elicitations {
		receipt := s.requests.receipt("elicitation", link.ElicitationID, corr, "link_required")
		result, askErr := s.requests.elicit(corr, receipt, link, nil)
		switch {
		case askErr != nil:
			return true, askErr, "link_required_unasked"
		case result.Action == elicitDecline:
			return true, errors.New("The server needs a link opened before this call can run, and you declined it."), "link_declined"
		case result.Action != elicitAccept:
			return true, errors.New("The server needs a link opened before this call can run, and the question was dismissed."), "link_dismissed"
		}
	}
	end := call.beginAsking()
	defer end()
	for _, done := range waits {
		select {
		case <-done:
		case <-ctx.Done():
			return true, errors.New("MCP call stopped while the server waited for a link to be finished"), "stopped_during_link"
		}
	}
	s.requests.log.Info("mcp client link required finished", "module", "mcp.client", "receipt", true, "server", s.serverName,
		"generation", s.generation, "operation_id", call.execution.OperationID, "tool_call_id", call.execution.ToolCallID,
		"links", len(waits), "effect", "the call is sent again")
	return true, nil, ""
}
