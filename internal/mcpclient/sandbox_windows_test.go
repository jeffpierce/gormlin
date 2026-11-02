//go:build windows

package mcpclient

import (
	"bytes"
	"context"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/sandbox"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// probeScript tries to read argv[1] and write argv[2] and prints both outcomes.
const probeScript = `const fs = require('fs'); const r = []; ` +
	`try { fs.readFileSync(process.argv[1]); r.push('read-ok') } catch (e) { r.push('read-' + e.code) } ` +
	`try { fs.writeFileSync(process.argv[2], 'x'); r.push('write-ok') } catch (e) { r.push('write-' + e.code) } ` +
	`process.stdout.write(r.join(' '))`

// A stdio server starts through the sandbox with the restricted token: no
// write limit, and the data root stays unreadable.
func TestStdioServerIsConfinedOnWindows(t *testing.T) {
	if _, err := exec.LookPath("node"); err != nil {
		t.Skipf("node is not installed: %v", err)
	}
	base := t.TempDir()
	data, ws, outside := filepath.Join(base, "data"), filepath.Join(base, "ws"), filepath.Join(base, "outside")
	for _, dir := range []string{data, ws, outside} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	secret := filepath.Join(data, "secret.txt")
	if err := os.WriteFile(secret, []byte("data-root-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, DataRoot: data, CacheRoot: filepath.Join(base, "cache"), Log: log}
	cfg := seam.MCPServerConfig{Name: "probe", Transport: "stdio", Command: "node", WorkingDirectory: ws,
		Arguments: []string{"-e", probeScript, secret, filepath.Join(outside, "made.txt")}}
	_, _, command, release, err := makeTransport(context.Background(), cfg, nil, "op", 1, 1, log, confiner)
	if err != nil {
		t.Fatal(err)
	}
	defer release()
	var out bytes.Buffer
	command.Stdout = &out
	if err := command.Run(); err != nil {
		t.Fatalf("probe server: %v", err)
	}
	t.Logf("stdio server probe: %s", out.String())
	if got := out.String(); got != "read-EPERM write-ok" {
		t.Fatalf("stdio server confinement wrong: %q\n%s", got, logs.String())
	}
	if !strings.Contains(logs.String(), "mechanism=windows_restricted_token") || !strings.Contains(logs.String(), "agent=mcp:probe") {
		t.Fatalf("receipt missing:\n%s", logs.String())
	}
}

// The retired Security.Sandboxes "mcp:<server>" entry refuses the launch.
func TestRetiredMCPSandboxEntryRefuses(t *testing.T) {
	confiner := &sandbox.Confiner{Security: func() seam.SecurityConfig {
		return seam.SecurityConfig{Sandboxes: []seam.AgentSandbox{{Agent: "mcp:probe", Mode: seam.SandboxContainer, Image: "x"}}}
	}}
	cfg := seam.MCPServerConfig{Name: "probe", Transport: "stdio", Command: "node"}
	_, _, _, _, err := makeTransport(context.Background(), cfg, nil, "op", 1, 1, slog.Default(), confiner)
	if err == nil || !strings.Contains(err.Error(), "retired entry") {
		t.Fatalf("retired entry did not refuse: %v", err)
	}
}
