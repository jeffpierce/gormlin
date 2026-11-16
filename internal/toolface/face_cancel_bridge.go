// Gormlin-native; nothing ported.
//
// face_cancel_bridge.go keeps one rule for every protocol revision: a client
// that closes the HTTP request carrying a tools/call cancels that call. The SDK
// does this itself only for current-revision (2026-07-28 and later) requests;
// an older request's handler runs detached from its POST, and the stateless
// session that ends with the POST waits for it instead of cancelling it. The
// bridge joins the two: the face's HTTP handler registers each POST's context
// under a fresh nonce carried in a private request header, and the tool handler
// derives the call's context from both the SDK's context and that POST's.
//
// The header is the face's own: a client's copy is removed before the nonce is
// set, so nothing a caller sends can name another request's context.
package toolface

import (
	"context"
	"crypto/rand"
	"errors"
	"net/http"
	"sync"

	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// bridgeHeader carries the nonce from the face's HTTP handler to its tool
// handler through the SDK, which hands the request headers to every handler.
const bridgeHeader = "X-Gormlin-Face-Request"

// errCarrierEnded is the cancellation cause the bridge sets.
var errCarrierEnded = errors.New("the HTTP request that carried this call ended")

// cancelBridge maps a nonce to the context of the POST that carries it.
type cancelBridge struct {
	mu       sync.Mutex
	carriers map[string]context.Context
}

// enter registers r's context for the life of the request and returns the
// function that forgets it, which the caller defers until the SDK is done.
func (b *cancelBridge) enter(r *http.Request) func() {
	r.Header.Del(bridgeHeader)
	nonce := rand.Text()
	b.mu.Lock()
	if b.carriers == nil {
		b.carriers = make(map[string]context.Context)
	}
	b.carriers[nonce] = r.Context()
	b.mu.Unlock()
	r.Header.Set(bridgeHeader, nonce)
	return func() {
		b.mu.Lock()
		delete(b.carriers, nonce)
		b.mu.Unlock()
	}
}

// bridgedCall is one call's context and the POST context it is joined to.
// carrier is nil when the call did not arrive through this face's listener.
type bridgedCall struct {
	ctx     context.Context
	carrier context.Context
	release func()
}

// bind derives the call's context: it ends when the SDK's context ends or when
// the carrying POST ends, whichever is first.
func (b *cancelBridge) bind(ctx context.Context, header http.Header) bridgedCall {
	nonce := header.Get(bridgeHeader)
	b.mu.Lock()
	carrier := b.carriers[nonce]
	b.mu.Unlock()
	if nonce == "" || carrier == nil {
		return bridgedCall{ctx: ctx, release: func() {}}
	}
	bound, cancel := context.WithCancelCause(ctx)
	stop := context.AfterFunc(carrier, func() { cancel(errCarrierEnded) })
	return bridgedCall{ctx: bound, carrier: carrier, release: func() { stop(); cancel(nil) }}
}

func requestHeader(req *mcp.CallToolRequest) http.Header {
	if extra := req.GetExtra(); extra != nil {
		return extra.Header
	}
	return nil
}

// lifetimeKey marks a request context with the listener lifetime it was served
// under, so a cancellation can say whether the face was stopping.
type lifetimeKey struct{}

// logCancelled records one cancelled call: which protocol era, what ended it,
// and which mechanism carried the cancellation. Arguments and results never
// appear.
func (s *Server) logCancelled(call bridgedCall, protocol, tool string) {
	how := "cancelled"
	if call.carrier != nil && call.carrier.Err() != nil {
		how = "client_closed_request"
		if lifetime, ok := call.carrier.Value(lifetimeKey{}).(context.Context); ok && lifetime.Err() != nil {
			how = "listener_stopped"
		}
	}
	mechanism := "sdk_request_cancellation"
	if errors.Is(context.Cause(call.ctx), errCarrierEnded) {
		mechanism = "face_cancel_bridge"
	}
	s.log().Info("tools/call cancelled", "receipt", true, "tool", tool, "protocol", protocol,
		"era", protocolEra(protocol), "how", how, "mechanism", mechanism)
}

// protocolEra names the two transport behaviours the face serves: current
// revisions carry their version on every request and need no initialize;
// legacy ones negotiate through initialize. A request that states no version
// is a legacy one: a current revision must state it.
func protocolEra(protocol string) string {
	if protocol != protocolNotStated && protocol >= "2026-07-28" {
		return "current"
	}
	return "legacy"
}
