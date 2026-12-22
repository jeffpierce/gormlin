package codex

import (
	"bytes"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// A Codex Project turn in a folder the host runs programs from gets a profile
// that only reads it, and is told why and what to do.
func TestProjectProfileOnlyReadsFoldersTheHostRunsFrom(t *testing.T) {
	home := scratchGitHome(t)
	program, app := t.TempDir(), filepath.Join(home, "work", "app")
	if err := os.MkdirAll(app, 0o700); err != nil {
		t.Fatal(err)
	}
	for root, writable := range map[string]bool{home: false, program: false, app: true} {
		boundary, err := credentialpaths.ProjectBoundary(root, nil, "agent:test", credentialpaths.Sources{ProgramDir: program})
		if err != nil {
			t.Fatal(err)
		}
		req := seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary, PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}
		var logs bytes.Buffer
		policy, failure := projectThreadPolicyFor(req, projectVersionTransport{version: "0.179.0"}, slog.New(slog.NewTextHandler(&logs, nil)))
		if failure != nil {
			t.Fatal(failure)
		}
		rules := policy.config["permissions"].(map[string]any)[policy.id].(map[string]any)["filesystem"].(map[string]any)[":workspace_roots"].(map[string]string)
		readOnly := rules["."] == "read" && rules[".git"] == ""
		told := strings.Contains(provider.HostContextInstructions(req), "Choose repository") && strings.Contains(logs.String(), "cause_type=project_read_only_")
		if readOnly == writable || told == writable {
			t.Errorf("%s: rules %v, told %v, want writable=%v; log %s", root, rules, told, writable, &logs)
		}
	}
}

// The same with a real Codex and its own sandbox.
func TestRealCodexProjectOnlyReadsFoldersTheHostRunsFrom(t *testing.T) {
	codex, home := witnessCodexHome(t)
	program := filepath.Join(home, "programs", "Gormlin")
	app := filepath.Join(home, "work", "app")
	for _, dir := range []string{home, program, filepath.Join(program, "cef"), app} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(dir, "file.txt"), []byte("fixture text\n"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for root, writable := range map[string]bool{home: false, program: false, filepath.Join(program, "cef"): false, app: true} {
		policy := codex.policy(t, root, credentialpaths.Sources{ProgramDir: program})
		out := codex.run(t, codex.thread(t, policy), "cat file.txt", "echo made > made.txt", "echo more >> file.txt")
		if !strings.Contains(out[0], "fixture text") {
			t.Errorf("%s: could not read: %s", root, out[0])
		}
		_, err := os.Stat(filepath.Join(root, "made.txt"))
		data, _ := os.ReadFile(filepath.Join(root, "file.txt"))
		if (err == nil) != writable || (string(data) != "fixture text\n") != writable {
			t.Errorf("%s: made %v, file %q, want writable=%v", root, err == nil, data, writable)
		}
	}
}

// witnessCodexHome starts the Codex named in GORMLIN_WITNESS_CODEX with a
// scratch home folder.
func witnessCodexHome(t *testing.T) (*realCodex, string) {
	t.Helper()
	if os.Getenv("GORMLIN_WITNESS_CODEX") == "" {
		t.Skip("set GORMLIN_WITNESS_CODEX to a Codex 0.174 or later to run it")
	}
	env := os.Environ()
	home := scratchGitHome(t)
	env = slices.DeleteFunc(env, func(e string) bool { return strings.HasPrefix(e, "HOME=") || strings.HasPrefix(e, "HOMEPATH=") })
	temp := t.TempDir()
	env = append(env, "USERPROFILE="+home, "TEMP="+temp, "TMP="+temp, "TMPDIR="+temp, "GCM_INTERACTIVE=never")
	if runtime.GOOS != "windows" {
		env = append(env, "HOME="+home)
	}
	return startRealCodex(t, os.Getenv("GORMLIN_WITNESS_CODEX"), t.TempDir(), env), home
}
