package mcpclient

import (
	"bytes"
	"context"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/askuser"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// The fake server is the official SDK's own server on a loopback listener in
// this process, so Gormlin's real manager, transport and session code talk to
// it exactly as to any streamable-HTTP server.

const modernProtocol, legacyProtocol = "2026-07-28", "2025-11-25"

type lockedLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *lockedLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}

// lines returns the logged lines containing every one of the given words.
func (l *lockedLog) lines(words ...string) []string {
	l.mu.Lock()
	defer l.mu.Unlock()
	var out []string
	for _, line := range strings.Split(l.buf.String(), "\n") {
		keep := line != ""
		for _, word := range words {
			keep = keep && strings.Contains(line, word)
		}
		if keep {
			out = append(out, line)
		}
	}
	return out
}

type fakeServerSetup struct {
	versions []string
	tools    func(*mcp.Server)
	options  *mcp.ServerOptions
	// sse serves the older HTTP+SSE transport, where every server message
	// arrives on one stream.
	sse bool
	// shared saves the server as Shared: every conversation's calls go
	// through its one connection.
	shared bool
}

type harness struct {
	t         *testing.T
	manager   *Manager
	questions *askuser.Service
	log       *lockedLog
	server    *mcp.Server
	name      string
}

func newHarness(t *testing.T, setup fakeServerSetup, bootRoot string) *harness {
	t.Helper()
	options := setup.options
	if options == nil {
		options = &mcp.ServerOptions{}
	}
	options.SupportedProtocolVersions = setup.versions
	server := mcp.NewServer(&mcp.Implementation{Name: "fake-asking-server", Version: "test"}, options)
	setup.tools(server)
	// The SDK serves 2026-07-28 only statelessly; a stateful server negotiates
	// the revision before it.
	stateless := len(setup.versions) == 1 && setup.versions[0] == modernProtocol
	var handler http.Handler = mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server },
		&mcp.StreamableHTTPOptions{Stateless: stateless})
	transport := "streamable-http"
	if setup.sse {
		handler, transport = mcp.NewSSEHandler(func(*http.Request) *mcp.Server { return server }, nil), "sse"
	}
	listener := httptest.NewServer(handler)
	t.Cleanup(listener.Close)
	logs := &lockedLog{}
	manager := NewManager(context.Background(), slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})), nil)
	t.Cleanup(func() { _ = manager.Close() })
	questions := askuser.New()
	manager.SetQuestions(questions)
	manager.SetWorkspaceRoots(bootRoot, "")
	name := "asking"
	cfg := seam.MCPServerConfig{Name: name, Enabled: true, Transport: seam.MCPTransport(transport), URL: listener.URL, Shared: &setup.shared}
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatalf("connect to the fake server: %v", err)
	}
	return &harness{t: t, manager: manager, questions: questions, log: logs, server: server, name: name}
}

// callContext is a tool call of one agent turn in one conversation.
func callContext(ctx context.Context, conversation, operation, toolCall, workspace string) context.Context {
	return tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: seam.OpaqueID(operation), ToolCallID: toolCall,
		WorkspaceRoot: workspace, AcceptedOrigin: &seam.AcceptedOrigin{Kind: "local-gui",
			AttachmentCoordinate: seam.AttachmentCoordinate{ConversationID: seam.OpaqueID(conversation)}}})
}

// answerNext waits for the next open question and answers it as the person would.
func (h *harness) answerNext(answer func(askuser.Question) askuser.Answer) askuser.Question {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if pending := h.questions.Pending(); len(pending) > 0 {
			q := pending[0]
			if _, err := h.questions.Answer(answer(q)); err != nil {
				h.t.Fatalf("answer question: %v", err)
			}
			return q
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("no question reached the card")
	return askuser.Question{}
}

func (h *harness) waitQuestion() askuser.Question {
	h.t.Helper()
	deadline := time.Now().Add(10 * time.Second)
	for time.Now().Before(deadline) {
		if pending := h.questions.Pending(); len(pending) > 0 {
			return pending[0]
		}
		time.Sleep(5 * time.Millisecond)
	}
	h.t.Fatal("no question reached the card")
	return askuser.Question{}
}

// receipts copies the server-request and capability receipts into the test
// output, where the run's evidence is read.
func (h *harness) receipts() {
	for _, words := range [][]string{{"capabilities negotiated"}, {"server request settled"}, {"roots changed"}, {"unit_kind=mcp.call"}, {"question shape"}, {"sampling"}, {"link required"}} {
		for _, line := range h.log.lines(words...) {
			h.t.Log(line)
		}
	}
}

func text(result seam.MCPCallResult) string {
	var decoded mcp.CallToolResult
	if err := decoded.UnmarshalJSON(result.Result); err != nil || len(decoded.Content) == 0 {
		return string(result.Result)
	}
	if content, ok := decoded.Content[0].(*mcp.TextContent); ok {
		return content.Text
	}
	return string(result.Result)
}
