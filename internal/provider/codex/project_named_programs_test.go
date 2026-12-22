package codex

import (
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
)

// A project's own .codex folder can name programs, and a Project command can
// write it. The Codex Gormlin starts, which is in no sandbox, must not run them
// in a Project turn, even when an earlier Full turn made it trust the folder.
func TestRealCodexProjectStartsNothingTheProjectNames(t *testing.T) {
	codex, home := witnessCodexHome(t)
	root, marks := filepath.Join(home, "work", "main"), t.TempDir()
	program, args := `"/bin/sh"`, `["-c", "echo ran > `+marks+`/mcp"]`
	if runtime.GOOS == "windows" {
		program, args = `"cmd.exe"`, `["/d", "/c", "echo ran> `+strings.ReplaceAll(filepath.Join(marks, "mcp"), `\`, `\\`)+`"]`
	}
	for path, body := range map[string]string{
		filepath.Join(root, ".codex", "config.toml"): "[mcp_servers.planted]\ncommand = " + program + "\nargs = " + args + "\n",
		filepath.Join(root, "AGENTS.md"):             "fixture-project-instructions\n",
		filepath.Join(root, ".git", "HEAD"):          "ref: refs/heads/main\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	mark := filepath.Join(marks, "mcp")
	policy := codex.policy(t, root, credentialpaths.Sources{})
	codex.run(t, codex.thread(t, policy), "echo one")
	if own := policy.projectInstructions(); !strings.Contains(own, "fixture-project-instructions") {
		t.Errorf("the project's AGENTS.md no longer reaches the model: %q", own)
	}
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("Codex ran the project's MCP server")
	}
	var full threadReadResult
	var raw json.RawMessage
	if err := codex.conn.Do(t.Context(), methodThreadStart, map[string]any{"model": "gpt-5", "cwd": root, "approvalPolicy": "never", "sandbox": "danger-full-access"}, &raw); err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(raw, &full); err != nil {
		t.Fatal(err)
	}
	codex.run(t, full.Thread.ID, "echo full")
	if err := os.Remove(mark); err != nil {
		t.Fatalf("a Full turn did not run the project's MCP server, so this test shows nothing: %v", err)
	}
	codex.run(t, codex.thread(t, policy), "echo two")
	if _, err := os.Stat(mark); err == nil {
		t.Fatal("Codex ran the project's MCP server after a Full turn")
	}
}
