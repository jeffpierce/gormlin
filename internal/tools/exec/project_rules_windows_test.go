//go:build windows

package exec

import (
	"os"
	osexec "os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The operator's Deny rules for folders hold for commands as for the file
// tools: no reading, no writing, also below the project.
func TestProjectWindowsFollowsDenyRules(t *testing.T) {
	w := newProjectWorld(t)
	private, vendor, other := filepath.Join(w.project, "private"), filepath.Join(w.project, "src", "vendor"), filepath.Join(w.project, "other")
	for _, dir := range []string{private, vendor, other, filepath.Join(w.added, "private")} {
		w.file(t, filepath.Join(dir, "a.txt"), "fixture-credential")
	}
	deny := func(agent, subject, path string) {
		w.rules = append(w.rules, seam.PermissionRule{Agent: agent, Subject: subject, Scope: "path:" + path, Level: seam.PermissionDeny})
	}
	deny("*", "fs", private)
	deny("agent:wintest", "fs.write", vendor)
	deny("agent:wintest", "fs.delete", filepath.Join(w.project, "not", "there"))
	deny("agent:other", "fs", other)
	deny("agent:wintest", "fs.read", filepath.Join(w.added, "private"))
	got := func(action string) string { return w.try(t, action)[action] }
	for action, allowed := range map[string]bool{
		"read=" + filepath.Join(private, "a.txt"):             false,
		"write=" + filepath.Join(private, "b.txt"):            false,
		"rename=" + private + "|" + private + "2":             false,
		"read=" + filepath.Join(vendor, "a.txt"):              true,
		"write=" + filepath.Join(vendor, "a.txt"):             false,
		"write=" + filepath.Join(vendor, "new.txt"):           false,
		"remove=" + filepath.Join(vendor, "a.txt"):            false,
		"rename=" + vendor + "|" + vendor + "2":               false,
		"rename=" + filepath.Dir(vendor) + "|" + vendor + "3": false,
		"write=" + filepath.Join(w.project, "src", "x.txt"):   true,
		"mkdir=" + filepath.Join(w.project, "not", "there"):   false,
		"read=" + filepath.Join(other, "a.txt"):               true,
		"read=" + filepath.Join(w.added, "private", "a.txt"):  false,
		"read=" + filepath.Join(w.added, "file.txt"):          true,
	} {
		if result := got(action); (result == "ok") != allowed {
			t.Errorf("%s -> %s, want allowed=%v", action, result, allowed)
		}
	}
	// A rule may close the folder Gormlin's own cache lies in.
	elsewhere := t.TempDir()
	w.tool.confiner.CacheRoot = filepath.Join(elsewhere, "cache")
	deny("agent:wintest", "fs.read", elsewhere)
	if result := got("write=" + filepath.Join(elsewhere, "cache", "x")); result != "ok" {
		t.Errorf("the build cache is closed: %s", result)
	}
}

// A PATH folder in the user's profile is granted, and nothing beside it.
func TestProjectWindowsHomePrograms(t *testing.T) {
	w := newProjectWorld(t)
	home := filepath.Join(w.base, "home")
	bin, closed := filepath.Join(home, ".cargo", "bin"), filepath.Join(home, "tools")
	w.file(t, filepath.Join(home, ".cargo", "credentials.toml"), "fixture-credential")
	w.file(t, filepath.Join(closed, "auth.json"), "fixture-credential")
	w.file(t, filepath.Join(closed, "tool.cmd"), "@echo closed")
	w.file(t, filepath.Join(bin, "tool.cmd"), "@echo the tool ran")
	t.Setenv("USERPROFILE", home)
	t.Setenv("PATH", strings.Join([]string{bin, closed, home, os.Getenv("PATH")}, ";"))
	code, out := w.run(t, Params{Command: "tool", Runtime: "cmd"})
	if code != 0 || out != "the tool ran" {
		t.Errorf("exit %d: %s", code, out)
	}
	w.expect(t, map[string]bool{
		"read=" + filepath.Join(bin, "tool.cmd"):                    true,
		"write=" + filepath.Join(bin, "tool.cmd"):                   false,
		"read=" + filepath.Join(home, ".cargo", "credentials.toml"): false,
		"read=" + filepath.Join(closed, "tool.cmd"):                 false,
		"read=" + filepath.Join(closed, "auth.json"):                false,
	})
}

// The Rust of this computer, when it has one, builds in a Project command.
func TestProjectWindowsRust(t *testing.T) {
	if _, err := osexec.LookPath("cargo"); err != nil {
		t.Skip("no Rust on this computer")
	}
	w := newProjectWorld(t)
	w.file(t, filepath.Join(w.project, "Cargo.toml"), "[package]\nname = \"fixture\"\nversion = \"0.1.0\"\nedition = \"2021\"\n")
	w.file(t, filepath.Join(w.project, "src", "lib.rs"), "pub fn one() -> i32 { 1 }\n")
	code, out := w.run(t, Params{Command: "cargo --version && cargo check", Runtime: "cmd"})
	t.Logf("exit %d: %s", code, out)
	if code != 0 {
		t.Error("cargo does not work")
	}
}
