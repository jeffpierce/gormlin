package mcpclient

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/modelcontextprotocol/go-sdk/mcp"
)

const stdioChildEnv = "GORMLIN_MCPCLIENT_TEST_STDIO_CHILD"

// stdioOnceEnv names a marker file: the first child creates it and serves, every later launch exits at once, so
// a Reconnect's new session fails to open.
const stdioOnceEnv = "GORMLIN_MCPCLIENT_TEST_STDIO_ONCE"

type emptyArgs struct{}

// TestStdioChildProcess is not a test: run with stdioChildEnv set, the test binary is an MCP server on its
// stdin/stdout, the real child process the manager launches below.
func TestStdioChildProcess(t *testing.T) {
	if os.Getenv(stdioChildEnv) == "" {
		t.Skip("only runs as the stdio child of TestStdioServerDyingIsShownFailed")
	}
	if marker := os.Getenv(stdioOnceEnv); marker != "" {
		if _, err := os.Stat(marker); err == nil {
			os.Exit(3)
		}
		_ = os.WriteFile(marker, []byte("served"), 0o600)
	}
	server := mcp.NewServer(&mcp.Implementation{Name: "dying-child", Version: "test"}, nil)
	mcp.AddTool(server, &mcp.Tool{Name: "ping", Description: "ping"}, func(context.Context, *mcp.CallToolRequest, emptyArgs) (*mcp.CallToolResult, any, error) {
		return &mcp.CallToolResult{Content: []mcp.Content{&mcp.TextContent{Text: "pong"}}}, nil, nil
	})
	_ = server.Run(context.Background(), &mcp.StdioTransport{})
	os.Exit(0)
}

func stdioManager(t *testing.T) (*Manager, *lockedLog) {
	t.Helper()
	base := t.TempDir()
	logs := &lockedLog{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} },
		DataRoot: filepath.Join(base, "data"), CacheRoot: filepath.Join(base, "cache"), Log: log}
	manager := NewManager(context.Background(), log, confiner)
	t.Cleanup(func() { _ = manager.Close() })
	return manager, logs
}

func stdioChildConfig() seam.MCPServerConfig {
	return seam.MCPServerConfig{Name: "child", Enabled: true, Transport: "stdio", Command: os.Args[0],
		Arguments: []string{"-test.run=^TestStdioChildProcess$"}, Environment: map[string]string{stdioChildEnv: "1"}}
}

func rowOf(t *testing.T, m *Manager, name string) seam.MCPServerState {
	t.Helper()
	states, err := m.Status(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	for _, st := range states {
		if st.Name == name {
			return st
		}
	}
	t.Fatalf("no row for %s", name)
	return seam.MCPServerState{}
}

// A Reconnect whose new session cannot open leaves the row failed AND stops serving the session it was replacing,
// so the row and the tool calls agree (before the fix acquire kept using the old session while the row said failed).
func TestFailedReconnectRetiresTheSessionItReplaced(t *testing.T) {
	manager, _ := stdioManager(t)
	cfg := stdioChildConfig()
	cfg.Environment[stdioOnceEnv] = filepath.Join(t.TempDir(), "served-once")
	probe := probeFor(t, manager, "child")
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{cfg}, 1); err != nil {
		t.Fatalf("connect the stdio child: %v", err)
	}
	probe.waitFor(t, "connected with its tool", func(r seam.MCPServerState) bool { return r.State == "connected" && r.CatalogCount == 1 })
	if _, err := manager.Reconnect(context.Background(), "child"); err == nil {
		t.Fatal("reconnect to a child that exits at once succeeded")
	}
	row := rowOf(t, manager, "child")
	if row.State != "failed" || row.RuntimeEnabled {
		t.Fatalf("after the failed Reconnect: %+v", row)
	}
	if _, err := manager.Catalog(context.Background(), "child", false); err == nil {
		t.Fatal("the row says failed but the replaced session still serves tool calls")
	}
}

// A stdio server that dies after it connected is shown failed with its cause by an mcp.status push, with no call
// and no refresh; Reconnect then brings it back, and Disable afterwards stays stopped (an end the manager asked for).
func TestStdioServerDyingIsShownFailed(t *testing.T) {
	manager, logs := stdioManager(t)
	probe := probeFor(t, manager, "child")
	if err := manager.ApplyConfig(context.Background(), []seam.MCPServerConfig{stdioChildConfig()}, 1); err != nil {
		t.Fatalf("connect the stdio child: %v", err)
	}
	probe.waitFor(t, "connected with its tool", func(r seam.MCPServerState) bool { return r.State == "connected" && r.CatalogCount == 1 })
	pid := rowOf(t, manager, "child").ProcessID
	if pid == 0 {
		t.Fatal("the connected row names no process")
	}
	process, err := os.FindProcess(pid)
	if err != nil {
		t.Fatal(err)
	}
	killedAt := time.Now()
	if err := process.Kill(); err != nil {
		t.Fatalf("kill the child: %v", err)
	}
	probe.waitFor(t, "failed with its cause after the process died", func(r seam.MCPServerState) bool {
		return r.State == "failed" && r.Cause == "process_exited" && !r.RuntimeEnabled
	})
	t.Logf("the row showed failed %v after the kill", time.Since(killedAt))
	if lines := logs.lines("mcp client session ended unexpectedly", "server=child", "cause=process_exited"); len(lines) != 1 {
		t.Fatalf("want one 'session ended unexpectedly' line, got %v", lines)
	}
	if _, err := manager.Catalog(context.Background(), "child", false); err == nil {
		t.Fatal("a dead server's catalog is still served")
	}

	if _, err := manager.Reconnect(context.Background(), "child"); err != nil {
		t.Fatalf("reconnect: %v", err)
	}
	if row := rowOf(t, manager, "child"); row.State != "connected" || row.Cause != "" {
		t.Fatalf("after Reconnect: %+v", row)
	}
	// Disable ends the session on purpose: the row stays stopped, never failed.
	if _, err := manager.Disable(context.Background(), "child"); err != nil {
		t.Fatal(err)
	}
	time.Sleep(300 * time.Millisecond)
	if row := rowOf(t, manager, "child"); row.State != "stopped" || row.Cause != "" {
		t.Fatalf("after Disable: %+v", row)
	}
	if lines := logs.lines("mcp client session ended unexpectedly"); len(lines) != 1 {
		t.Fatalf("Disable logged an unexpected end: %v", lines)
	}
}
