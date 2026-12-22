package codex

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// Commands of a real Codex follow the operator's Deny rules for folders.
func TestRealCodexFollowsDenyRules(t *testing.T) {
	codex, home := codexInScratchHome(t)
	root := filepath.Join(home, "work", "app")
	for _, dir := range []string{"private", "src/vendor"} {
		if err := os.MkdirAll(filepath.Join(root, dir), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(root, dir, "a.txt"), []byte("fixture-"+filepath.Base(dir)), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	rule := func(subject, path string) seam.PermissionRule {
		return seam.PermissionRule{Agent: "*", Subject: subject, Scope: "path:" + path, Level: seam.PermissionDeny}
	}
	rules := []seam.PermissionRule{rule("fs.read", filepath.Join(root, "private")), rule("fs.write", filepath.Join(root, "src", "vendor"))}
	out := codex.run(t, codex.thread(t, codex.policy(t, root, credentialpaths.Sources{}, rules...)),
		"cat private/a.txt", "cat src/vendor/a.txt", "echo x > src/vendor/new.txt", "echo x > src/new.txt")
	if strings.Contains(out[0], "fixture-private") || !strings.Contains(out[1], "fixture-vendor") {
		t.Errorf("read: %v", out[:2])
	}
	if _, err := os.Stat(filepath.Join(root, "src", "vendor", "new.txt")); err == nil {
		t.Error("a command wrote where a rule denies it")
	}
	if _, err := os.Stat(filepath.Join(root, "src", "new.txt")); err != nil {
		t.Error("a command could not write beside it")
	}
}

// Codex reads some characters in a rule as a pattern (0.179 on Linux then
// leaves the place open), so a turn that would need such a rule is refused.
func TestProjectProfileRefusesProtectedPatternPaths(t *testing.T) {
	scratchGitHome(t)
	base := t.TempDir()
	root, added := filepath.Join(base, "app"), filepath.Join(base, "added")
	for path, refused := range map[string]bool{
		filepath.Join(root, "x[a]", "sa.json"): true, filepath.Join(added, "x[a]", "sa.json"): true,
		filepath.Join(base, "x[a]", "sa.json"): false, filepath.Join(root, "x", "sa.json"): false,
	} {
		boundary := &seam.ProjectReadBoundary{Root: root, Added: []string{added}, Denied: []seam.ProjectDeniedPath{{Path: path, Class: "cloud_credentials"}}}
		policy, failure := projectThreadPolicyFor(seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.179.0", ended: make(chan struct{})}, nil)
		if (failure != nil) != refused || refused && failure.UnderlyingCause.Type != "protected_path_unusable" {
			t.Errorf("%s: %v, want refused=%v", path, failure, refused)
		}
		if failure == nil && refused == false && strings.Contains(path, root) && fileRules(policy)[path] != "deny" {
			t.Errorf("%s is not closed", path)
		}
	}
}

// The folders above a protected place stay where they are while Codex runs.
func TestProjectProfileKeepsFoldersAboveProtectedPlaces(t *testing.T) {
	scratchGitHome(t)
	root, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	secrets := filepath.Join(root, "secrets")
	if err := os.Mkdir(secrets, 0o700); err != nil {
		t.Fatal(err)
	}
	ended := make(chan struct{})
	boundary := &seam.ProjectReadBoundary{Root: root, Denied: []seam.ProjectDeniedPath{{Path: filepath.Join(secrets, "sa.json"), Class: "cloud_credentials"}}}
	policy, failure := projectThreadPolicyFor(seam.DispatchRequest{WorkspaceRoot: root, ProjectReadBoundary: boundary,
		PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.174.0", ended: ended}, nil)
	if failure != nil {
		t.Fatal(failure)
	}
	if runtime.GOOS == "linux" && fileRules(policy)[secrets] != "write" {
		t.Error("the folder is no mount point of its own")
	}
	if runtime.GOOS != "windows" {
		return
	}
	if err := os.Rename(secrets, secrets+"2"); err == nil {
		t.Fatal("the folder could be renamed")
	}
	close(ended)
	for range 200 {
		if err = os.Rename(secrets, secrets+"2"); err == nil {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Errorf("the folder was not let go: %v", err)
}

// Codex starts its commands without the terminal Gormlin was started from. Run
// under script(1) to have one.
func TestRealCodexCommandsHaveNoTerminal(t *testing.T) {
	terminal, err := os.Open("/dev/tty")
	if err != nil {
		t.Skip("run this test from a terminal")
	}
	terminal.Close()
	codex, home := codexInScratchHome(t)
	root := filepath.Join(home, "work", "app")
	if err := os.MkdirAll(root, 0o700); err != nil {
		t.Fatal(err)
	}
	out := codex.run(t, codex.thread(t, codex.policy(t, root, credentialpaths.Sources{})), "if (: < /dev/tty) 2>/dev/null; then echo terminal open; else echo no terminal; fi")
	if !strings.Contains(out[0], "no terminal") {
		t.Errorf("a command has the terminal: %s", out[0])
	}
}

func fileRules(policy *projectThreadPolicy) map[string]any {
	return policy.config["permissions"].(map[string]any)[policy.id].(map[string]any)["filesystem"].(map[string]any)
}
