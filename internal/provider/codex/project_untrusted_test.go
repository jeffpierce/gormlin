package codex

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Project turn starts its thread with the project untrusted, says that it
// ignores the project's .codex folder, and still carries its AGENTS.md.
func TestProjectThreadIgnoresTheProjectsCodexFolder(t *testing.T) {
	scratchGitHome(t)
	root, outside := t.TempDir(), t.TempDir()
	denied := filepath.Join(root, "keys")
	for path, body := range map[string]string{filepath.Join(root, ".codex", "config.toml"): "", filepath.Join(root, "AGENTS.md"): "fixture-instructions\n",
		filepath.Join(denied, "id"): "fixture-credential\n", filepath.Join(outside, "file"): "fixture-outside\n"} {
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	transport := &projectStartTransport{projectVersionTransport: projectVersionTransport{version: "0.179.0"}}
	req := seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: &seam.ProjectReadBoundary{Root: root, Denied: []seam.ProjectDeniedPath{{Path: denied, Class: "ssh_keys"}}},
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject},
		Continuation:   &seam.ContinuationControl{Decision: seam.ContinuationDecision{Mode: seam.ContinuationEmpty}}}
	start := func() string {
		t.Helper()
		hostMCP := &hostMCPOperation{log: log}
		defer hostMCP.release()
		if _, failure, err := New("binding", transport, log).prepareSession(t.Context(), req, hostMCP); err != nil || failure != nil {
			t.Fatalf("%v %v", failure, err)
		}
		return transport.params["developerInstructions"].(string)
	}
	if got := start(); !strings.Contains(got, "fixture-instructions") || !strings.Contains(got, "never outranks") {
		t.Errorf("instructions lack the project's file: %s", got)
	}
	projects := transport.params["config"].(map[string]any)["projects"].(map[string]any)
	names := []string{root}
	if runtime.GOOS == "windows" {
		names = append(names, strings.ToLower(root))
	}
	for _, name := range names {
		if level, _ := projects[name].(map[string]string); level["trust_level"] != "untrusted" {
			t.Errorf("%s is not untrusted: %v", name, projects)
		}
	}
	if !strings.Contains(logs.String(), "ignores the project's own .codex folder") {
		t.Errorf("no receipt: %s", &logs)
	}
	// A link a command could make leads neither out of the project nor to a key.
	for target, leaked := range map[string]string{filepath.Join(outside, "file"): "fixture-outside", filepath.Join("keys", "id"): "fixture-credential"} {
		override := filepath.Join(root, "AGENTS.override.md")
		if err := os.Symlink(target, override); err != nil {
			t.Skip(err) // Windows needs Developer Mode
		}
		if got := start(); strings.Contains(got, leaked) || !strings.Contains(got, "fixture-instructions") {
			t.Errorf("link to %s: %s", target, got)
		}
		if err := os.Remove(override); err != nil {
			t.Fatal(err)
		}
	}
}
