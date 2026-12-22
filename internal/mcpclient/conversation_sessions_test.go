package mcpclient

import (
	"context"
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// sessionTools has "session", which answers with the MCP session that served
// the call, and "count", which counts calls on that session: server state a
// conversation would see from another conversation if they shared a session.
func sessionTools(server *mcp.Server) {
	mcp.AddTool(server, &mcp.Tool{Name: "session"}, func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: req.Session.ID()}}}, nil, nil
	})
	var mu sync.Mutex
	counts := map[string]int{}
	mcp.AddTool(server, &mcp.Tool{Name: "count"}, func(_ context.Context, req *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		mu.Lock()
		counts[req.Session.ID()]++
		n := counts[req.Session.ID()]
		mu.Unlock()
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: strings.Repeat("x", n)}}}, nil, nil
	})
}

func newSessionHarness(t *testing.T, shared bool) *harness {
	t.Helper()
	return newHarness(t, fakeServerSetup{versions: []string{legacyProtocol}, tools: sessionTools, shared: shared}, "")
}

// inConversation is a tool call made by an agent turn in the conversation; an
// empty conversation is a call that carries none.
func inConversation(conversation string) context.Context {
	if conversation == "" {
		return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "operation-none", ToolCallID: "tool-call"})
	}
	return tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: seam.OpaqueID("operation-" + conversation),
		ToolCallID: "tool-call", ConversationTarget: seam.ConversationCoordinate{ConversationID: seam.OpaqueID(conversation)}})
}

func (h *harness) text(conversation, tool string) string {
	h.t.Helper()
	result, err := h.manager.Call(inConversation(conversation), h.name, tool, json.RawMessage(`{}`))
	if err != nil {
		h.t.Fatalf("%s in %q: %v", tool, conversation, err)
	}
	var body struct {
		Content []struct {
			Text string `json:"text"`
		} `json:"content"`
	}
	if err := json.Unmarshal(result.Result, &body); err != nil || len(body.Content) != 1 {
		h.t.Fatalf("%s in %q: unreadable result %s (%v)", tool, conversation, result.Result, err)
	}
	return body.Content[0].Text
}

func (h *harness) state() seam.MCPServerState {
	h.t.Helper()
	states, err := h.manager.Status(context.Background())
	if err != nil || len(states) != 1 {
		h.t.Fatalf("status: %v %v", states, err)
	}
	return states[0]
}

func (h *harness) waitConversationSessions(want int) {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if h.state().ConversationSessions == want {
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatalf("conversation sessions = %d, want %d", h.state().ConversationSessions, want)
}

func TestEachConversationGetsItsOwnSession(t *testing.T) {
	h := newSessionHarness(t, false)
	a1, b1, none := h.text("conversation-A", "session"), h.text("conversation-B", "session"), h.text("", "session")
	a2 := h.text("conversation-A", "session")
	if a1 != a2 {
		t.Fatalf("one conversation's calls went to two sessions: %q then %q", a1, a2)
	}
	if a1 == b1 || a1 == none || b1 == none {
		t.Fatalf("sessions are shared: A=%q B=%q no conversation=%q", a1, b1, none)
	}
	// Server state follows the session: B's calls do not count A's.
	if got := h.text("conversation-A", "count") + "|" + h.text("conversation-A", "count") + "|" + h.text("conversation-B", "count"); got != "x|xx|x" {
		t.Fatalf("counts across conversations = %q, want x|xx|x", got)
	}
	if got := h.state(); got.ConversationSessions != 2 || got.State != "connected" {
		t.Fatalf("status = %+v, want connected with 2 conversation sessions", got)
	}
	if opened := h.log.lines("conversation session opened"); len(opened) != 2 {
		t.Fatalf("opened %d conversation sessions, want 2:\n%s", len(opened), strings.Join(opened, "\n"))
	}
	if scoped := h.log.lines("unit_kind=mcp.call", "session_scope=conversation"); len(scoped) == 0 {
		t.Fatal("mcp.call events do not say the call went to the conversation's session")
	}
}

func TestSharedServerKeepsOneSession(t *testing.T) {
	h := newSessionHarness(t, true)
	a, b, none := h.text("conversation-A", "session"), h.text("conversation-B", "session"), h.text("", "session")
	if a != b || a != none {
		t.Fatalf("a shared server's calls went to different sessions: A=%q B=%q none=%q", a, b, none)
	}
	if got := h.state().ConversationSessions; got != 0 {
		t.Fatalf("conversation sessions = %d on a shared server", got)
	}
}

func TestConcurrentFirstCallsOpenOneSession(t *testing.T) {
	h := newSessionHarness(t, false)
	const calls = 8
	ids := make(chan string, calls)
	var wg sync.WaitGroup
	for range calls {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ids <- h.text("conversation-A", "session")
		}()
	}
	wg.Wait()
	close(ids)
	first := ""
	for id := range ids {
		if first == "" {
			first = id
		}
		if id != first {
			t.Fatalf("concurrent first calls used two sessions: %q and %q", first, id)
		}
	}
	if opened := h.log.lines("conversation session opened"); len(opened) != 1 {
		t.Fatalf("opened %d sessions for one conversation, want 1", len(opened))
	}
}

func TestEndConversationClosesItsSession(t *testing.T) {
	h := newSessionHarness(t, false)
	before := h.text("conversation-A", "session")
	h.text("conversation-B", "session")
	h.manager.EndConversation("conversation-A")
	h.waitConversationSessions(1)
	if after := h.text("conversation-A", "session"); after == before {
		t.Fatalf("an ended conversation's next call reused its old session %q", before)
	}
	if closed := h.log.lines("conversation session closed", "reason=conversation_ended", "conversation_id=conversation-A"); len(closed) != 1 {
		t.Fatalf("conversation end logged %d times, want 1", len(closed))
	}
}

// The end returns at once and lets a call in flight finish on its session.
func TestEndConversationLetsACallInFlightFinish(t *testing.T) {
	h := newSessionHarness(t, false)
	s, err := h.manager.acquireForCall(inConversation("conversation-A"), h.name)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	h.manager.EndConversation("conversation-A")
	h.waitConversationSessions(0)
	select {
	case <-s.done:
		t.Fatal("the session closed under a call in flight")
	case <-time.After(50 * time.Millisecond):
	}
	s.release()
	select {
	case <-s.done:
	case <-time.After(10 * time.Second):
		t.Fatal("the ended conversation's session stayed open")
	}
}
func TestIdleConversationSessionCloses(t *testing.T) {
	old := conversationIdle
	conversationIdle = 50 * time.Millisecond
	t.Cleanup(func() { conversationIdle = old })
	h := newSessionHarness(t, false)
	before := h.text("conversation-A", "session")
	h.waitConversationSessions(0)
	if after := h.text("conversation-A", "session"); after == before {
		t.Fatalf("the conversation's call after the idle close reused session %q", before)
	}
	if closed := h.log.lines("conversation session closed", "reason=idle"); len(closed) != 1 {
		t.Fatalf("idle close logged %d times, want 1", len(closed))
	}
}

// A call in flight keeps its session open past the idle time.
func TestIdleCloseWaitsForCallInFlight(t *testing.T) {
	old := conversationIdle
	conversationIdle = 20 * time.Millisecond
	t.Cleanup(func() { conversationIdle = old })
	h := newSessionHarness(t, false)
	h.text("conversation-A", "session") // opens the session and arms the idle close
	s, err := h.manager.acquireForCall(inConversation("conversation-A"), h.name)
	if err != nil {
		t.Fatalf("acquire: %v", err)
	}
	time.Sleep(5 * conversationIdle)
	if got := h.state().ConversationSessions; got != 1 {
		s.release()
		t.Fatalf("a session in use was closed as idle (%d open)", got)
	}
	s.release()
	h.waitConversationSessions(0)
}

// A conversation's session that ends on its own affects only that
// conversation: the server stays connected, the end is not a warning, and the
// conversation's next call opens a fresh session.
func TestConversationSessionEndIsIsolated(t *testing.T) {
	h := newSessionHarness(t, false)
	before := h.text("conversation-A", "session")
	other := h.text("conversation-B", "session")
	h.manager.mu.RLock()
	lane := h.manager.servers[h.name].lanes["conversation-A"]
	h.manager.mu.RUnlock()
	_ = lane.session.client.Close() // the transport ends without the manager asking
	h.waitConversationSessions(1)
	if got := h.state(); got.State != "connected" || got.Cause != "" {
		t.Fatalf("one conversation's session end changed the server row: %+v", got)
	}
	if after := h.text("conversation-A", "session"); after == before {
		t.Fatalf("the conversation reused its ended session %q", before)
	}
	if still := h.text("conversation-B", "session"); still != other {
		t.Fatalf("another conversation's session changed: %q then %q", other, still)
	}
	if ended := h.log.lines("conversation session ended", "level=INFO", "conversation_id=conversation-A"); len(ended) != 1 {
		t.Fatalf("conversation session end logged %d times at INFO, want 1", len(ended))
	}
	if warned := h.log.lines("level=WARN", "session ended"); len(warned) != 0 {
		t.Fatalf("a conversation's own session end warned:\n%s", strings.Join(warned, "\n"))
	}
}

// Replacing the server's connection (Reconnect, a changed configuration)
// takes the conversations' sessions with it.
func TestReconnectReplacesConversationSessions(t *testing.T) {
	h := newSessionHarness(t, false)
	before := h.text("conversation-A", "session")
	if _, err := h.manager.Reconnect(context.Background(), h.name); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	h.waitConversationSessions(0)
	if after := h.text("conversation-A", "session"); after == before {
		t.Fatalf("the conversation kept its session %q across Reconnect", before)
	}
}

func TestDisableClosesConversationSessions(t *testing.T) {
	h := newSessionHarness(t, false)
	h.text("conversation-A", "session")
	h.manager.mu.RLock()
	session := h.manager.servers[h.name].lanes["conversation-A"].session
	h.manager.mu.RUnlock()
	if _, err := h.manager.Disable(context.Background(), h.name); err != nil {
		t.Fatalf("disable: %v", err)
	}
	select {
	case <-session.done:
	case <-time.After(10 * time.Second):
		t.Fatal("Disable left the conversation's session open")
	}
	if got := h.state().ConversationSessions; got != 0 {
		t.Fatalf("conversation sessions = %d after Disable", got)
	}
	if _, err := h.manager.Call(inConversation("conversation-A"), h.name, "session", json.RawMessage(`{}`)); err == nil {
		t.Fatal("a call reached a disabled server")
	}
}
