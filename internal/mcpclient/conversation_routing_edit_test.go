package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// An edit that turns Shared on or off changes where calls go only when its
// connection takes over: while the replacement's handshake is held open, every
// call goes on the way the live connection was opened.
func TestEditRoutesByTheLiveConnectionUntilTheSwap(t *testing.T) {
	for _, toShared := range []bool{true, false} {
		name := "to_own_sessions"
		if toShared {
			name = "to_shared"
		}
		t.Run(name, func(t *testing.T) {
			h := newSessionHarness(t, !toShared)
			a, b := h.text("conversation-A", "session"), h.text("conversation-B", "session")

			reached, release := make(chan struct{}), make(chan struct{})
			var first sync.Once
			handler := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return h.server }, nil)
			replacement := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				first.Do(func() { close(reached); <-release })
				handler.ServeHTTP(w, r)
			}))
			t.Cleanup(replacement.Close)
			// The listener waits for its open streams, so the manager closes first.
			t.Cleanup(func() { _ = h.manager.Close() })
			var once sync.Once
			letGo := func() { once.Do(func() { close(release) }) }
			t.Cleanup(letGo)

			h.manager.mu.RLock()
			edited := cloneConfig(h.manager.servers[h.name].config)
			h.manager.mu.RUnlock()
			edited.URL, edited.Shared = replacement.URL, &toShared
			applied := make(chan error, 1)
			go func() {
				applied <- h.manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{edited}, 2)
			}()
			select {
			case <-reached:
			case <-time.After(10 * time.Second):
				t.Fatal("the edit's connection never started its handshake")
			}

			if got := h.text("conversation-A", "session"); got != a {
				t.Errorf("conversation A moved from session %q to %q before the edit connected", a, got)
			}
			if got := h.text("conversation-B", "session"); got != b {
				t.Errorf("conversation B moved from session %q to %q before the edit connected", b, got)
			}

			letGo()
			if err := <-applied; err != nil {
				t.Fatalf("apply the edit: %v", err)
			}
			a2, b2 := h.text("conversation-A", "session"), h.text("conversation-B", "session")
			if a2 == a || b2 == b {
				t.Fatalf("a call stayed on the replaced connection: A %q then %q, B %q then %q", a, a2, b, b2)
			}
			if (a2 == b2) != toShared {
				t.Fatalf("after the swap A=%q B=%q, want one session: %t", a2, b2, toShared)
			}
		})
	}
}
