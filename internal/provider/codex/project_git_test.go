package codex

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// scratchGitHome is a home folder with a git configuration that holds a name,
// a sign-in and a program, and its own cache folder, for this process only.
func scratchGitHome(t *testing.T) string {
	t.Helper()
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(home, ".gitconfig"))
	t.Setenv("LOCALAPPDATA", filepath.Join(home, "cache"))
	t.Setenv("XDG_CACHE_HOME", filepath.Join(home, "cache"))
	for _, setting := range [][2]string{{"user.name", "Scratch Person"}, {"user.email", "scratch@example.test"}, {"core.autocrlf", "false"},
		{"http.extraHeader", "Authorization: fixture-token"}, {"alias.run", "!fixture-program"}} {
		if out, err := exec.Command("git", "config", "--global", setting[0], setting[1]).CombinedOutput(); err != nil {
			t.Fatalf("git config: %v %s", err, out)
		}
	}
	return home
}

func TestProjectProfileGivesGitTheKeptSettings(t *testing.T) {
	scratchGitHome(t)
	root := t.TempDir()
	policy := func() *projectThreadPolicy {
		t.Helper()
		p, failure := projectThreadPolicyFor(seam.DispatchRequest{ProjectReadBoundary: &seam.ProjectReadBoundary{Root: root},
			PermissionTier: seam.ResolvedPermissionTier{Tier: seam.PermissionTierProject}}, projectVersionTransport{version: "0.174.0"}, nil)
		if failure != nil {
			t.Fatal(failure)
		}
		return p
	}
	first := policy()
	set := first.config["shell_environment_policy"].(map[string]any)["set"].(map[string]string)
	path := set["GIT_CONFIG_GLOBAL"]
	filesystem := first.config["permissions"].(map[string]any)[first.id].(map[string]any)["filesystem"].(map[string]any)
	roots, _ := filesystem[":workspace_roots"].(map[string]string)
	if roots[".git"] != "write" {
		t.Errorf("commits are refused in an ordinary repository: %v", filesystem)
	}
	if filesystem[path] != "read" || len(first.config["shell_environment_policy"].(map[string]any)) != 1 {
		t.Fatalf("settings file is not granted, or more than the set table is sent: %v", first.config)
	}
	read := func() string {
		data, err := os.ReadFile(path)
		if err != nil {
			t.Fatal(err)
		}
		return string(data)
	}
	if got := read(); !strings.Contains(got, `name = "Scratch Person"`) || !strings.Contains(got, "Project mode keeps your saved sign-ins") ||
		strings.Contains(got, "fixture-") {
		t.Errorf("unexpected settings: %s", got)
	}
	if out, err := exec.Command("git", "config", "--global", "user.name", "Renamed Person").CombinedOutput(); err != nil {
		t.Fatalf("git config: %v %s", err, out)
	}
	if second := policy(); second.id != first.id || !strings.Contains(read(), "Renamed Person") {
		t.Errorf("an open thread does not see the changed name: %s", read())
	}
	// A configuration git cannot read leaves the last good settings.
	if err := os.WriteFile(os.Getenv("GIT_CONFIG_GLOBAL"), []byte("[broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	if third := policy(); third.id != first.id || !strings.Contains(read(), "Renamed Person") {
		t.Errorf("an unreadable configuration lost the settings: %s", read())
	}
	// Without a place for the file git still runs, and the thread is another one.
	t.Setenv("LOCALAPPDATA", os.Getenv("GIT_CONFIG_GLOBAL"))
	t.Setenv("XDG_CACHE_HOME", os.Getenv("GIT_CONFIG_GLOBAL"))
	t.Setenv("HOME", os.Getenv("GIT_CONFIG_GLOBAL"))
	last := policy()
	if last.gitConfig != os.DevNull || last.id == first.id {
		t.Errorf("fallback uses %s with profile %s", last.gitConfig, last.id)
	}
}
