package main

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

type mcpEndLog struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

func (l *mcpEndLog) Write(p []byte) (int, error) {
	l.mu.Lock()
	defer l.mu.Unlock()
	return l.buf.Write(p)
}
func (l *mcpEndLog) has(text string) bool {
	l.mu.Lock()
	defer l.mu.Unlock()
	return strings.Contains(l.buf.String(), text)
}

// The host's conversation store and external MCP clients, joined as the window
// joins them: archiving or deleting a conversation closes the session it holds.
// A saved Microsoft 365 entry with no shared setting is applied as shared.
func TestArchiveAndDeleteCloseTheConversationsMCPSession(t *testing.T) {
	for _, action := range []string{"archive", "delete"} {
		t.Run(action, func(t *testing.T) {
			ctx, root := context.Background(), t.TempDir()
			logs := &mcpEndLog{}
			log := slog.New(slog.NewTextHandler(logs, nil))
			server := mcp.NewServer(&mcp.Implementation{Name: "fake", Version: "test"}, nil)
			mcp.AddTool(server, &mcp.Tool{Name: "ping"}, func(context.Context, *mcp.CallToolRequest, struct{}) (*mcp.CallToolResult, any, error) {
				return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil, nil
			})
			listener := httptest.NewServer(mcp.NewStreamableHTTPHandler(func(*http.Request) *mcp.Server { return server }, nil))
			t.Cleanup(listener.Close)
			h, err := homes.Open(root, log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { _ = h.Close() })
			seed := config.Defaults().WithDataRoot(root)
			seed.BootstrapConfigPath = filepath.Join(root, "gormlin.json")
			seed.MCPServers = []seam.MCPServerConfig{
				{Name: "fake", Enabled: true, Transport: "streamable-http", URL: listener.URL},
				{Name: "work-mail", Transport: "stdio", Command: "npx", Arguments: []string{"@softeria/ms-365-mcp-server"}},
			}
			authority, err := config.OpenAuthorityWithOptions(ctx, h, seed, config.InitialSeedOptions{}, log)
			if err != nil {
				t.Fatal(err)
			}
			t.Cleanup(func() { authority.Close() })
			store := conversation.NewStore(h, log)
			if err := store.EnableTranscriptFiles(filepath.Join(root, "transcripts")); err != nil {
				t.Fatal(err)
			}
			route, err := store.EnsureStandingRoute(ctx)
			if err != nil {
				t.Fatal(err)
			}
			clients := newExternalMCPClients(ctx, authority, log, root)
			t.Cleanup(func() { _ = clients.Close() })
			store.SetConversationEndObserver(clients.manager.EndConversation)

			sessions := func() (seam.MCPServerState, int) {
				states, err := clients.manager.Status(ctx)
				if err != nil || len(states) == 0 {
					return seam.MCPServerState{}, 0
				}
				return states[0], states[0].ConversationSessions
			}
			for deadline := time.Now().Add(10 * time.Second); ; time.Sleep(5 * time.Millisecond) {
				if state, _ := sessions(); state.State == "connected" {
					break
				}
				if time.Now().After(deadline) {
					t.Fatal("the fake server never connected")
				}
			}
			id := route.Target.ConversationID
			call := tools.WithExecutionContext(ctx, tools.ExecutionContext{OperationID: "op", ToolCallID: "call",
				ConversationTarget: seam.ConversationCoordinate{ConversationID: id}})
			if _, err := clients.manager.Call(call, "fake", "ping", json.RawMessage(`{}`)); err != nil {
				t.Fatal(err)
			}
			if _, open := sessions(); open != 1 {
				t.Fatalf("conversation sessions = %d before the %s, want 1", open, action)
			}
			apply := store.ArchiveConversation
			if action == "delete" {
				apply = store.DeleteConversation
			}
			if _, err := apply(ctx, seam.ConversationArchiveCommand{ConversationID: id, By: "operator"}); err != nil {
				t.Fatal(err)
			}
			if _, open := sessions(); open != 0 || !logs.has("reason=conversation_ended") {
				t.Fatalf("conversation sessions = %d after the %s, want 0 with its receipt", open, action)
			}
			if !logs.has("cause=microsoft_365_entry_without_shared_setting") || !logs.has("work-mail") {
				t.Fatal("the Microsoft 365 entry without a shared setting was not applied as shared")
			}
		})
	}
}
