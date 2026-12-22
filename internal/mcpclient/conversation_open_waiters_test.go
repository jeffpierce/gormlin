package mcpclient

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// openGate is an MCP server whose session opens can be held, one test server
// per connection. Each open starts with one server/discover request.
type openGate struct {
	url     string
	opens   atomic.Int32
	hold    atomic.Int32 // hold every open from this one on; 0 holds none
	reached chan struct{}
	release func()
}

func newOpenGate(t *testing.T, h *harness) *openGate {
	t.Helper()
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.server }, nil)
	released := make(chan struct{})
	var once sync.Once
	g := &openGate{reached: make(chan struct{}, 8), release: func() { once.Do(func() { close(released) }) }}
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Mcp-Method") == "server/discover" {
			if from := g.hold.Load(); g.opens.Add(1) >= from && from > 0 {
				g.reached <- struct{}{}
				<-released
			}
		}
		handler.ServeHTTP(w, r)
	}))
	g.url = server.URL
	// Cleanups run last first: let go, close the manager, then the listener,
	// which waits for its open streams.
	t.Cleanup(server.Close)
	t.Cleanup(func() { _ = h.manager.Close() })
	t.Cleanup(g.release)
	return g
}

func (g *openGate) waitHeld(t *testing.T, what string) {
	t.Helper()
	select {
	case <-g.reached:
	case <-time.After(10 * time.Second):
		t.Fatalf("%s never started its handshake", what)
	}
}

func (h *harness) connectTo(url string, revision uint64) {
	h.t.Helper()
	h.manager.mu.RLock()
	edited := cloneConfig(h.manager.servers[h.name].config)
	h.manager.mu.RUnlock()
	edited.URL = url
	if err := h.manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{edited}, revision); err != nil {
		h.t.Fatalf("apply revision %d: %v", revision, err)
	}
}

// firstCallHeldOn connects the server to live, holds a call without a
// conversation on that connection so that it outlives its replacement, and
// starts conversation A's first call, whose open is held.
func firstCallHeldOn(t *testing.T, h *harness, live *openGate) <-chan error {
	t.Helper()
	h.connectTo(live.url, 2)
	inUse, err := h.manager.acquireForCall(inConversation(""), h.name)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(inUse.release)
	live.hold.Store(1)
	called := make(chan error, 1)
	go func() {
		_, err := h.manager.Call(inConversation("conversation-A"), h.name, "session", json.RawMessage(`{}`))
		called <- err
	}()
	live.waitHeld(t, "the conversation's session")
	return called
}

// A first call waiting on an open under a replaced connection goes on when the
// replacement is up, not when the obsolete handshake returns.
func TestReplacedConnectionWakesACallWaitingOnItsOpen(t *testing.T) {
	h := newSessionHarness(t, false)
	live, replacement := newOpenGate(t, h), newOpenGate(t, h)
	called := firstCallHeldOn(t, h, live)
	h.connectTo(replacement.url, 3)
	select {
	case err := <-called:
		if err != nil {
			t.Fatalf("the first call failed although the replacement was connected: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the first call still waits for the handshake of the replaced connection")
	}
	h.waitConversationSessions(1)
}

// Ending a conversation refuses its call that lost its first open to a
// replacement and is getting another session.
func TestEndConversationRefusesACallThatIsOpeningAgain(t *testing.T) {
	h := newSessionHarness(t, false)
	live, replacement := newOpenGate(t, h), newOpenGate(t, h)
	replacement.hold.Store(2) // the first open is the server's own connection
	called := firstCallHeldOn(t, h, live)
	h.connectTo(replacement.url, 3)
	h.manager.EndConversation("conversation-A")
	live.release()
	replacement.release()
	select {
	case err := <-called:
		if !errors.Is(err, errConversationEnded) {
			t.Fatalf("a call ran after its conversation ended: err = %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the ended conversation's call never returned")
	}
	h.waitConversationSessions(0)
	h.manager.mu.RLock()
	left := len(h.manager.callers)
	h.manager.mu.RUnlock()
	if left != 0 {
		t.Fatalf("%d conversations still have waiting calls", left)
	}
	if h.text("conversation-A", "session") == "" { // it can come back
		t.Fatal("the conversation's later call got no session")
	}
}
