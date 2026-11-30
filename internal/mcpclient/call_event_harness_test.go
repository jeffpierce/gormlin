package mcpclient

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

// intercept answers one POST in place of the real server; it returns false to
// let the server answer. sessionID is the Mcp-Session-Id the client sent.
type intercept func(w http.ResponseWriter, method string, id json.RawMessage, sessionID string) bool

// eventRig is a real SDK server behind an HTTP handler that can replace any
// answer, and a manager whose JSON log is kept at the given floor.
type eventRig struct {
	t       *testing.T
	manager *Manager
	server  *httptest.Server
	log     *lockedLog
	release chan struct{}
	// resume, when set, answers a GET that resumes an event stream (one with
	// a Last-Event-ID) in place of the real server.
	resume atomic.Pointer[http.HandlerFunc]
}

func newEventRig(t *testing.T, floor slog.Level, answer intercept) *eventRig {
	t.Helper()
	return newEventRigWith(t, floor, answer, nil)
}

// newEventRigWith is newEventRig with the server's config changed by edit.
func newEventRigWith(t *testing.T, floor slog.Level, answer intercept, edit func(*seam.MCPServerConfig)) *eventRig {
	t.Helper()
	rig := &eventRig{t: t, log: &lockedLog{}, release: make(chan struct{})}
	server := mcp.NewServer(&mcp.Implementation{Name: "event-fixture", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "echo"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "echo"}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "wait"}, func(ctx context.Context, _ *mcp.CallToolRequest, _ struct{}) (*mcp.CallToolResult, any, error) {
		select {
		case <-ctx.Done():
		case <-rig.release:
		}
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "late"}}}, nil, nil
	})
	mcp.AddTool(server, &mcp.Tool{Name: "secret"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "s"}}}, nil, nil
	})
	inner := mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil)
	rig.server = httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if resume := rig.resume.Load(); resume != nil && r.Method == http.MethodGet && r.Header.Get("Last-Event-ID") != "" {
			(*resume)(w, r)
			return
		}
		if r.Method == http.MethodPost && answer != nil {
			body, _ := io.ReadAll(r.Body)
			r.Body = io.NopCloser(bytes.NewReader(body))
			var m struct {
				ID     json.RawMessage `json:"id"`
				Method string          `json:"method"`
			}
			_ = json.Unmarshal(body, &m)
			if answer(w, m.Method, m.ID, r.Header.Get("Mcp-Session-Id")) {
				return
			}
		}
		inner.ServeHTTP(w, r)
	}))
	t.Cleanup(func() {
		select {
		case <-rig.release:
		default:
			close(rig.release)
		}
		rig.server.Close()
	})
	rig.manager = NewManager(context.Background(), slog.New(slog.NewJSONHandler(rig.log, &slog.HandlerOptions{Level: floor})), nil)
	t.Cleanup(func() { _ = rig.manager.Close() })
	cfg := seam.MCPServerConfig{Name: "fixture", Enabled: true, Transport: "streamable-http", URL: rig.server.URL,
		HiddenTools: []string{"secret"}}
	if edit != nil {
		edit(&cfg)
	}
	if err := rig.manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatalf("connect: %v", err)
	}
	return rig
}

func (r *eventRig) call(ctx context.Context, tool string) error {
	_, err := r.manager.Call(ctx, "fixture", tool, nil)
	return err
}

// callEvents is every mcp.call unit event written so far, decoded.
func (r *eventRig) callEvents() []map[string]any {
	r.log.mu.Lock()
	raw := r.log.buf.String()
	r.log.mu.Unlock()
	var out []map[string]any
	for _, line := range strings.Split(raw, "\n") {
		var event map[string]any
		if json.Unmarshal([]byte(line), &event) == nil && event["unit_kind"] == "mcp.call" {
			out = append(out, event)
		}
	}
	return out
}

// onlyEvent is the one mcp.call event, failing unless exactly one was written.
func (r *eventRig) onlyEvent() map[string]any {
	r.t.Helper()
	events := r.callEvents()
	if len(events) != 1 {
		r.t.Fatalf("mcp.call events = %d, want 1: %v", len(events), events)
	}
	return events[0]
}

func group(event map[string]any, name string) map[string]any {
	g, _ := event[name].(map[string]any)
	return g
}

// answerJSON writes one JSON-RPC message as an application/json answer.
func answerJSON(w http.ResponseWriter, body string) {
	w.Header().Set("Content-Type", "application/json")
	_, _ = w.Write([]byte(body))
}

func onToolsCall(do func(w http.ResponseWriter, id json.RawMessage, sessionID string)) intercept {
	return func(w http.ResponseWriter, method string, id json.RawMessage, sessionID string) bool {
		if method != "tools/call" {
			return false
		}
		do(w, id, sessionID)
		return true
	}
}

func within(t *testing.T, limit time.Duration, run func()) {
	t.Helper()
	done := make(chan struct{})
	go func() { defer close(done); run() }()
	select {
	case <-done:
	case <-time.After(limit):
		t.Fatalf("did not finish within %v", limit)
	}
}
