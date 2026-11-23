package mcpclient

import (
	"context"
	"net/http"
	"net/http/httptest"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// statusProbe is a StateChangeSink that records what the manager's account of one server was at the moment
// of each mcp.status push. Reading the manager from inside Changed also proves the push is made outside its locks.
type statusProbe struct {
	m      *Manager
	server string
	mu     sync.Mutex
	rows   []seam.MCPServerState
	bad    []string
}

func (p *statusProbe) Changed(topic seam.StateTopic, scope string, _ int64) {
	if topic != seam.StateTopicMCPStatus || scope != seam.StateScopeGlobal {
		p.mu.Lock()
		p.bad = append(p.bad, string(topic)+"/"+scope)
		p.mu.Unlock()
		return
	}
	states, _ := p.m.Status(context.Background())
	p.mu.Lock()
	defer p.mu.Unlock()
	row := seam.MCPServerState{Name: p.server, State: "absent"}
	for _, st := range states {
		if st.Name == p.server {
			row = st
		}
	}
	p.rows = append(p.rows, row)
}

func (p *statusProbe) seen(match func(seam.MCPServerState) bool) bool {
	p.mu.Lock()
	defer p.mu.Unlock()
	for _, row := range p.rows {
		if match(row) {
			return true
		}
	}
	return false
}

func (p *statusProbe) waitFor(t *testing.T, what string, match func(seam.MCPServerState) bool) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		if p.seen(match) {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	p.mu.Lock()
	defer p.mu.Unlock()
	t.Fatalf("no mcp.status push saw %s; rows at pushes: %+v (other topics: %v)", what, p.rows, p.bad)
}

func probeFor(t *testing.T, m *Manager, server string) *statusProbe {
	t.Helper()
	p := &statusProbe{m: m, server: server}
	m.SetStateChangeSink(p)
	return p
}

// Adding a server pushes connecting, then its settled state (connected, with its tools; or failed with its cause).
func TestStatusPushedWhenAServerIsAddedAndConnects(t *testing.T) {
	game := newSubscribingServer(t, modernProtocol, true)
	t.Cleanup(func() { game.close(t) })
	manager, _, _ := subscriptionManager(t)
	probe := probeFor(t, manager, "game")
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{serverConfig("game", game.listener.URL)}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	probe.waitFor(t, "connecting", func(r seam.MCPServerState) bool { return r.State == "connecting" })
	probe.waitFor(t, "connected with its tool", func(r seam.MCPServerState) bool { return r.State == "connected" && r.CatalogCount == 1 })
	if _, err := manager.Disable(context.Background(), "game"); err != nil {
		t.Fatal(err)
	}
	probe.waitFor(t, "stopped after Disable", func(r seam.MCPServerState) bool { return r.State == "stopped" && !r.RuntimeEnabled })
	if err := manager.ApplyConfig(context.Background(), nil, 2); err != nil {
		t.Fatal(err)
	}
	probe.waitFor(t, "the row gone after the server is removed", func(r seam.MCPServerState) bool { return r.State == "absent" })
}

func TestStatusPushedWhenAServerFailsWithItsCause(t *testing.T) {
	denied := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) { w.WriteHeader(http.StatusUnauthorized) }))
	defer denied.Close()
	manager := NewManager(context.Background(), nil, nil)
	defer manager.Close()
	probe := probeFor(t, manager, "locked")
	_ = manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{serverConfig("locked", denied.URL)}, 1)
	probe.waitFor(t, "auth_required with its cause", func(r seam.MCPServerState) bool { return r.State == "auth_required" && r.Cause != "" })
}

// A subscription the server acknowledges after the connect moves the listening count with no manager call, and a
// want set for a server that is not connected changes the heartbeat's answer; both push.
func TestStatusPushedWhenSubscriptionsMove(t *testing.T) {
	game := newSubscribingServer(t, modernProtocol, true)
	t.Cleanup(func() { game.close(t) })
	manager, _, _ := subscriptionManager(t)
	probe := probeFor(t, manager, "game")
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{serverConfig("game", game.listener.URL)}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	probe.waitFor(t, "connected", func(r seam.MCPServerState) bool { return r.State == "connected" })
	manager.SetResourceWants([]seam.MCPResourceWant{{Server: "game", URI: gameState}})
	probe.waitFor(t, "one subscription listening", func(r seam.MCPServerState) bool { return r.ResourcesSubscribed == 1 })
	game.close(t)
	// Pushes before this one saw 1; a later push must see the stream's end.
	deadline := time.Now().Add(5 * time.Second)
	for time.Now().Before(deadline) {
		probe.mu.Lock()
		last := probe.rows[len(probe.rows)-1]
		probe.mu.Unlock()
		if last.ResourcesSubscribed == 0 {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatal("no mcp.status push followed the listen stream ending")
}
