package mcpclient

import (
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The far side is the official go-sdk v1.8.0 server on a loopback listener:
// this protects the wire contract heartbeat triggers rest on (subscribe, the
// server's acknowledgement, notifications/resources/updated with the session
// generation, and the states the client reports when the server goes away
// or never offered subscriptions).

const gameState = "sts2://game/state"

type subscribingServer struct {
	server   *mcp.Server
	listener *httptest.Server
	asked    chan string
}

// newSubscribingServer serves one tool and one resource; subscribable sets
// the SDK's SubscribeHandler, which is what declares resources.subscribe.
func newSubscribingServer(t *testing.T, version string, subscribable bool) *subscribingServer {
	t.Helper()
	s := &subscribingServer{asked: make(chan string, 8)}
	options := &mcp.ServerOptions{SupportedProtocolVersions: []string{version}}
	if subscribable {
		options.SubscribeHandler = func(_ context.Context, req *mcp.SubscribeRequest) error { s.asked <- req.Params.URI; return nil }
		options.UnsubscribeHandler = func(context.Context, *mcp.UnsubscribeRequest) error { return nil }
	}
	s.server = mcp.NewServer(&mcp.Implementation{Name: "fake-game", Version: "test"}, options)
	mcp.AddTool(s.server, &mcp.Tool{Name: "echo"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo"}}}, nil, nil
	})
	s.server.AddResource(&mcp.Resource{URI: gameState, Name: "state", MIMEType: "application/json"}, textResource(`{"MARKSTATE":1}`))
	s.listener = httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return s.server },
		&mcp.StreamableHTTPOptions{Stateless: version == modernProtocol}))
	return s
}

// close drops every client connection, then unwinds the listen handlers the
// SDK parks until a write fails (mcp_test.go TestResourceSubscriptions_Streamable).
func (s *subscribingServer) close(t *testing.T) {
	s.listener.CloseClientConnections()
	_ = s.server.ResourceUpdated(context.Background(), &mcp.ResourceUpdatedNotificationParams{URI: gameState})
	done := make(chan struct{})
	go func() { s.listener.Close(); close(done) }()
	select {
	case <-done:
	case <-time.After(10 * time.Second):
		t.Log("loopback listener still had a parked handler after 10s")
	}
}

func subscriptionManager(t *testing.T) (*Manager, *lockedLog, chan seam.MCPResourceUpdate) {
	logs := &lockedLog{}
	manager := NewManager(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), nil)
	t.Cleanup(func() { _ = manager.Close() })
	updates := make(chan seam.MCPResourceUpdate, 8)
	manager.SetResourceUpdateSink(func(u seam.MCPResourceUpdate) { updates <- u })
	return manager, logs, updates
}

func serverConfig(name, url string) seam.MCPServerConfig {
	return seam.MCPServerConfig{Name: name, Enabled: true, Transport: "streamable-http", URL: url}
}

// waitState polls the manager's account of one want until it matches.
func waitState(t *testing.T, m *Manager, w seam.MCPResourceWant, state, cause string, within time.Duration) seam.MCPResourceSubscriptionState {
	t.Helper()
	deadline := time.Now().Add(within)
	var last seam.MCPResourceSubscriptionState
	for time.Now().Before(deadline) {
		for _, st := range m.ResourceSubscriptions() {
			if st.Server == w.Server && st.URI == w.URI {
				last = st
				if st.State == state && st.Cause == cause {
					return st
				}
			}
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s %s: want %s/%q, last %+v", w.Server, w.URI, state, cause, last)
	return last
}

func status(t *testing.T, m *Manager, name string) seam.MCPServerState {
	t.Helper()
	states, _ := m.Status(context.Background())
	for _, st := range states {
		if st.Name == name {
			return st
		}
	}
	t.Fatalf("no status row for %s", name)
	return seam.MCPServerState{}
}

func waitUpdate(t *testing.T, updates chan seam.MCPResourceUpdate) seam.MCPResourceUpdate {
	t.Helper()
	select {
	case u := <-updates:
		return u
	case <-time.After(10 * time.Second):
		t.Fatal("no resource update reached the sink")
		return seam.MCPResourceUpdate{}
	}
}

func subscriptionReceipts(t *testing.T, logs *lockedLog) {
	for _, line := range logs.lines("mcp client resource") {
		t.Log(line)
	}
	for _, line := range logs.lines("mcp client server offers") {
		t.Log(line)
	}
	if lines := logs.lines("MARKSTATE"); len(lines) > 0 {
		t.Fatalf("resource content reached the log: %s", lines[0])
	}
	if lines := logs.lines(gameState); len(lines) > 0 {
		t.Fatalf("a resource uri reached the log: %s", lines[0])
	}
}

func TestResourceSubscriptionOverModernProtocol(t *testing.T) {
	game := newSubscribingServer(t, modernProtocol, true)
	plain := newSubscribingServer(t, modernProtocol, false)
	t.Cleanup(func() { plain.close(t) })
	manager, logs, updates := subscriptionManager(t)
	want := seam.MCPResourceWant{Server: "game", URI: gameState}
	// Wanted before the server is connected: the session reconciles as it opens.
	manager.SetResourceWants([]seam.MCPResourceWant{want})
	waitState(t, manager, want, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseNotConfigured, time.Second)
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{serverConfig("game", game.listener.URL)}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	listening := waitState(t, manager, want, seam.MCPSubscriptionListening, "", 5*time.Second)
	select {
	case uri := <-game.asked:
		t.Logf("server's SubscribeHandler saw the uri (%v)", uri == gameState)
	case <-time.After(time.Second):
		t.Fatal("the server's SubscribeHandler was not reached")
	}
	row := status(t, manager, "game")
	if row.ResourcesSubscribed != 1 || listening.Generation != row.Generation || row.ProtocolVersion != modernProtocol {
		t.Fatalf("row %+v, subscription %+v", row, listening)
	}
	t.Logf("listening: generation=%d resources_subscribed=%d protocol=%s", listening.Generation, row.ResourcesSubscribed, row.ProtocolVersion)

	_ = game.server.ResourceUpdated(context.Background(), &mcp.ResourceUpdatedNotificationParams{URI: gameState})
	got := waitUpdate(t, updates)
	if got.Server != "game" || got.URI != gameState || got.Generation != row.Generation || got.ObservedAt.IsZero() {
		t.Fatalf("update %+v, want generation %d", got, row.Generation)
	}
	t.Logf("sink received server=%s generation=%d observed_at=%s", got.Server, got.Generation, got.ObservedAt.Format(time.RFC3339Nano))

	// The server goes away: its listen stream ends while the session lives.
	game.close(t)
	waitState(t, manager, want, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseListenEnded, 5*time.Second)
	if n := status(t, manager, "game").ResourcesSubscribed; n != 0 {
		t.Fatalf("resources_subscribed %d after the listen ended", n)
	}
	// Reconnecting finds no server: the row fails and the want reads disconnected.
	if _, err := manager.Reconnect(context.Background(), "game"); err == nil {
		t.Fatal("reconnect to a closed server succeeded")
	}
	waitState(t, manager, want, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseDisconnected, time.Second)

	// A server that does not declare resources.subscribe is never asked.
	configs := []seam.MCPServerConfig{serverConfig("game", game.listener.URL), serverConfig("plain", plain.listener.URL)}
	// "game" is closed and its failed Reconnect left it with no session, so ApplyConfig tries it again and reports
	// that failure; "plain" must still connect.
	_ = manager.ApplyConfig(context.Background(), configs, 2)
	if row := status(t, manager, "plain"); row.State != "connected" {
		t.Fatalf("connect the second server: %+v", row)
	}
	other := seam.MCPResourceWant{Server: "plain", URI: gameState}
	manager.SetResourceWants([]seam.MCPResourceWant{want, other})
	notOffered := waitState(t, manager, other, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseNotOffered, 5*time.Second)
	if notOffered.Generation != status(t, manager, "plain").Generation {
		t.Fatalf("not offered on generation %d", notOffered.Generation)
	}
	select {
	case <-plain.asked:
		t.Fatal("a server without resources.subscribe was asked")
	default:
	}
	// The new wants re-ask the closed server; its refused listen on a failed
	// row still reads disconnected.
	waitState(t, manager, want, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseDisconnected, time.Second)
	// Disabling the server reads server_disabled.
	if _, err := manager.Disable(context.Background(), "plain"); err != nil {
		t.Fatalf("disable: %v", err)
	}
	waitState(t, manager, other, seam.MCPSubscriptionNotListening, seam.MCPSubscriptionCauseDisabled, time.Second)
	subscriptionReceipts(t, logs)
}

func TestResourceSubscriptionOverLegacyProtocol(t *testing.T) {
	game := newSubscribingServer(t, legacyProtocol, true)
	t.Cleanup(func() { game.close(t) })
	manager, logs, updates := subscriptionManager(t)
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{serverConfig("game", game.listener.URL)}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	want := seam.MCPResourceWant{Server: "game", URI: gameState}
	manager.SetResourceWants([]seam.MCPResourceWant{want})
	listening := waitState(t, manager, want, seam.MCPSubscriptionListening, "", 5*time.Second)
	row := status(t, manager, "game")
	if row.ProtocolVersion != legacyProtocol || row.ResourcesSubscribed != 1 || listening.Generation != row.Generation {
		t.Fatalf("row %+v, subscription %+v", row, listening)
	}
	_ = game.server.ResourceUpdated(context.Background(), &mcp.ResourceUpdatedNotificationParams{URI: gameState})
	if got := waitUpdate(t, updates); got.URI != gameState || got.Generation != row.Generation {
		t.Fatalf("update %+v", got)
	}
	// No longer wanted: the client asks resources/unsubscribe.
	manager.SetResourceWants(nil)
	deadline := time.Now().Add(5 * time.Second)
	for len(logs.lines("mcp client resource unsubscribed", "outcome=released")) == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	if n := status(t, manager, "game").ResourcesSubscribed; n != 0 {
		t.Fatalf("resources_subscribed %d after unsubscribe", n)
	}
	subscriptionReceipts(t, logs)
}
