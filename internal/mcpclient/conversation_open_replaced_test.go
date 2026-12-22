package mcpclient

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// A conversation's first call can be opening its session when an edit replaces
// the server's connection. The call then goes to the replacement: the server
// is up, so the caller must not be told that its connection is closing.
func TestFirstCallFollowsAnEditThatReplacesTheConnection(t *testing.T) {
	h := newSessionHarness(t, false)
	handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.server }, nil)

	var hold atomic.Bool
	reached, release := make(chan struct{}), make(chan struct{})
	var first, once sync.Once
	live := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if hold.Load() {
			first.Do(func() { close(reached) })
			<-release
		}
		handler.ServeHTTP(w, r)
	}))
	t.Cleanup(live.Close)
	replacement := httptest.NewServer(handler)
	t.Cleanup(replacement.Close)
	// The listeners wait for their open streams, so the manager closes first.
	t.Cleanup(func() { _ = h.manager.Close() })
	letGo := func() { once.Do(func() { close(release) }) }
	t.Cleanup(letGo)

	h.manager.mu.RLock()
	edited := cloneConfig(h.manager.servers[h.name].config)
	h.manager.mu.RUnlock()
	apply := func(url string, revision uint64) {
		t.Helper()
		edited.URL = url
		if err := h.manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{edited}, revision); err != nil {
			t.Fatalf("apply revision %d: %v", revision, err)
		}
	}
	apply(live.URL, 2)

	hold.Store(true)
	called := make(chan error, 1)
	go func() {
		_, err := h.manager.Call(inConversation("conversation-A"), h.name, "session", json.RawMessage(`{}`))
		called <- err
	}()
	select {
	case <-reached:
	case <-time.After(10 * time.Second):
		t.Fatal("the conversation's session never started its handshake")
	}
	apply(replacement.URL, 3)
	letGo()

	select {
	case err := <-called:
		if err != nil {
			t.Fatalf("the first call failed although the replacement was connected: %v", err)
		}
	case <-time.After(10 * time.Second):
		t.Fatal("the first call never finished after the replacement connected")
	}
	h.waitConversationSessions(1)
}
