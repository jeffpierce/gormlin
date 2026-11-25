package mcpclient

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// A first connect that runs out of the handshake is tried exactly once more, and the retry's outcome is logged.
func TestFirstConnectTimeoutIsRetriedOnce(t *testing.T) {
	oldHandshake, oldDelay := handshakeTimeout, timeoutRetryDelay
	handshakeTimeout, timeoutRetryDelay = 300*time.Millisecond, 50*time.Millisecond
	defer func() { handshakeTimeout, timeoutRetryDelay = oldHandshake, oldDelay }()
	var first atomic.Bool
	release := make(chan struct{})
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if first.CompareAndSwap(false, true) {
			select { // the first connect hangs past the handshake
			case <-r.Context().Done():
			case <-release:
			}
			return
		}
		w.WriteHeader(http.StatusUnauthorized) // the retry gets an answer
	}))
	defer server.Close()
	defer close(release) // before Close, which waits for the hung request
	var logs lockedBuffer
	manager := NewManager(context.Background(), slog.New(slog.NewJSONHandler(&logs, nil)), nil)
	defer manager.Close()
	config := seam.MCPServerConfig{Name: "slow-start", Enabled: true, Transport: "streamable-http", URL: server.URL}
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{config}, 1); err == nil || !strings.Contains(err.Error(), "timed_out") {
		t.Fatalf("first connect = %v, want timed_out", err)
	}
	deadline := time.Now().Add(10 * time.Second)
	for !strings.Contains(logs.String(), `"outcome":"failed"`) {
		if time.Now().After(deadline) {
			t.Fatalf("retry never finished:\n%s", logs.String())
		}
		time.Sleep(20 * time.Millisecond)
	}
	time.Sleep(200 * time.Millisecond) // room for a second retry that must not happen
	text := logs.String()
	if strings.Count(text, `"outcome":"scheduled"`) != 1 || strings.Count(text, "mcp client retry after boot timeout") != 2 {
		t.Fatalf("want one scheduled retry and one outcome:\n%s", text)
	}
	states, _ := manager.Status(context.Background())
	if len(states) != 1 || states[0].State != "auth_required" || states[0].Generation != 0 {
		t.Fatalf("status after retry = %+v", states)
	}
}
