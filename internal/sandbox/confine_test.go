//go:build linux || darwin

package sandbox

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// fixture is a fake data root with a secret, a fake keychain store under a
// fake HOME, a workspace and a sibling folder outside every writable root.
type fixture struct {
	confiner  *Confiner
	workspace string
	outside   string
	secret    string
	keychain  string
}

func newFixture(t *testing.T) fixture {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(base, "home")
	f := fixture{
		workspace: filepath.Join(base, "ws"),
		outside:   filepath.Join(base, "outside"),
	}
	dataRoot := filepath.Join(base, "data")
	f.secret = filepath.Join(dataRoot, "settings.json")
	if runtimeIsDarwin() {
		f.keychain = filepath.Join(home, "Library", "Keychains", "login.keychain-db")
	} else {
		f.keychain = filepath.Join(home, ".local", "share", "keyrings", "login.keyring")
	}
	for _, dir := range []string{f.workspace, f.outside, dataRoot, filepath.Dir(f.keychain)} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{f.secret, f.keychain} {
		if err := os.WriteFile(file, []byte("secret"), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("HOME", home)
	t.Setenv("XDG_RUNTIME_DIR", filepath.Join(base, "run"))
	f.confiner = &Confiner{Security: func() seam.SecurityConfig { return seam.SecurityConfig{} }, DataRoot: dataRoot, CacheRoot: filepath.Join(base, "cache")}
	return f
}

// run executes script through sh in the sandbox and returns combined output.
func (f fixture) run(t *testing.T, full bool, script string) (string, error) {
	t.Helper()
	policy := f.confiner.PolicyFor("agent:test", full, f.workspace)
	confined, err := f.confiner.Confine(policy, Request{Executable: "/bin/sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatalf("confine: %v", err)
	}
	defer confined.Release()
	cmd := exec.Command(confined.Executable, confined.Args...)
	cmd.Dir = f.workspace
	cmd.Env = confined.Env
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func TestConfinedChildCannotReadProtectedPaths(t *testing.T) {
	f := newFixture(t)
	for _, path := range []string{f.secret, f.keychain} {
		out, err := f.run(t, false, `cat "`+path+`"`)
		if err == nil || strings.Contains(out, "secret") {
			t.Fatalf("child read %s: err=%v out=%q", path, err, out)
		}
	}
	// Full access blocks nothing (project lead, 2026-11-10): the same reads succeed.
	for _, path := range []string{f.secret, f.keychain} {
		if out, err := f.run(t, true, `cat "`+path+`"`); err != nil || !strings.Contains(out, "secret") {
			t.Fatalf("full access child could not read %s: err=%v out=%q", path, err, out)
		}
	}
}

func TestConfinedChildWritesOnlyWorkspaceAndTemp(t *testing.T) {
	f := newFixture(t)
	if out, err := f.run(t, false, `echo hi > "`+f.workspace+`/made" && echo hi > "$TMPDIR/made" && mkdir -p "$GOCACHE" && echo hi > "$GOCACHE/made"`); err != nil {
		t.Fatalf("write to workspace/temp/tool cache failed: %v %s", err, out)
	}
	if _, err := os.Stat(filepath.Join(f.workspace, "made")); err != nil {
		t.Fatalf("workspace write not visible on the host: %v", err)
	}
	if out, err := f.run(t, false, `echo hi > "`+f.outside+`/made"`); err == nil {
		t.Fatalf("child wrote outside workspace and temp: %s", out)
	}
	if _, err := os.Stat(filepath.Join(f.outside, "made")); err == nil {
		t.Fatal("outside file exists on the host")
	}
	if out, err := f.run(t, true, `echo hi > "`+f.outside+`/made"`); err != nil {
		t.Fatalf("full tier could not write outside the workspace: %v %s", err, out)
	}
}

func TestConfinedChildSeesMinimalEnvironment(t *testing.T) {
	f := newFixture(t)
	t.Setenv("GH_TOKEN", "leak")
	out, err := f.run(t, false, `env`)
	if err != nil || strings.Contains(out, "GH_TOKEN") || !strings.Contains(out, "GORMLIN_WORKSPACE="+f.workspace) {
		t.Fatalf("environment wrong: err=%v out=%q", err, out)
	}
}

func TestContainerModeIsRefusedHere(t *testing.T) {
	f := newFixture(t)
	f.confiner.Security = func() seam.SecurityConfig {
		return seam.SecurityConfig{Sandboxes: []seam.AgentSandbox{{Agent: "agent:test", Mode: seam.SandboxContainer, Image: "x"}}}
	}
	policy := f.confiner.PolicyFor("agent:test", false, f.workspace)
	if _, err := f.confiner.Confine(policy, Request{Executable: "/bin/sh"}); err == nil {
		t.Fatal("container mode was confined by the OS mechanism")
	}
}
