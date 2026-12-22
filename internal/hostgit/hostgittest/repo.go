// Package hostgittest builds scratch repositories whose own configuration
// names programs, to show that the host's git starts none of them. Each
// program only writes a marker file.
package hostgittest

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// Repo is a scratch repository on branch main with one commit, a scratch home
// and a folder for markers.
type Repo struct {
	t       *testing.T
	Dir     string
	Home    string
	markers string
}

// New makes the repository. The user's own git configuration is replaced by an
// empty scratch file for the length of the test.
func New(t *testing.T) *Repo {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git not installed")
	}
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	r := &Repo{t: t, Dir: filepath.Join(base, "repo"), Home: filepath.Join(base, "home"), markers: filepath.Join(base, "markers")}
	for _, dir := range []string{r.Dir, r.Home, r.markers} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}

	r.isolate()
	r.Git("config", "--global", "core.autocrlf", "false")
	r.Git("config", "--global", "user.name", "Scratch")
	r.Git("config", "--global", "user.email", "scratch@example.invalid")
	r.Git("init", "-q", "-b", "main")
	r.Write("a.txt", "one\n")
	r.Commit("base")
	return r
}

func (r *Repo) isolate() { Isolate(r.t, r.Home) }

// Isolate keeps every git of the test, plain or the host's, away from the
// user's own configuration, credential helpers, ssh agent and prompts. The
// configuration files are scratch files in home; the system one switches off
// helpers and signing, and the home variables cover a git whose GIT_*
// variables were taken away.
func Isolate(t *testing.T, home string) {
	t.Helper()
	global, system := filepath.Join(home, ".gitconfig"), filepath.Join(home, "system-gitconfig")
	for path, body := range map[string]string{
		global: "[credential]\n\thelper =\n\tinteractive = false\n[commit]\n\tgpgSign = false\n",
		system: "",
	} {
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for name, value := range map[string]string{"HOME": home, "USERPROFILE": home, "XDG_CONFIG_HOME": filepath.Join(home, ".config"),
		"GIT_CONFIG_GLOBAL": global, "GIT_CONFIG_SYSTEM": system, "GIT_TERMINAL_PROMPT": "0", "GIT_ASKPASS": "", "SSH_ASKPASS": "",
		"SSH_ASKPASS_REQUIRE": "never", "SSH_AUTH_SOCK": "", "GCM_INTERACTIVE": "never", "GNUPGHOME": filepath.Join(home, "gnupg")} {
		t.Setenv(name, value)
	}
}

// Main runs a package's tests with no git of theirs reading the user's own
// configuration or asking for anything.
func Main(m *testing.M) {
	home, err := os.MkdirTemp("", "hostgittest-")
	if err != nil {
		panic(err)
	}
	empty := filepath.Join(home, "gitconfig")
	if err := os.WriteFile(empty, nil, 0o600); err != nil {
		panic(err)
	}
	for name, value := range map[string]string{"GIT_CONFIG_GLOBAL": empty, "GIT_CONFIG_SYSTEM": empty, "GIT_TERMINAL_PROMPT": "0",
		"GIT_ASKPASS": "", "SSH_ASKPASS": "", "SSH_ASKPASS_REQUIRE": "never", "SSH_AUTH_SOCK": "", "GCM_INTERACTIVE": "never"} {
		os.Setenv(name, value)
	}
	code := m.Run()
	os.RemoveAll(home)
	os.Exit(code)
}

// Git runs plain git in the repository, as a sandboxed command would.
func (r *Repo) Git(args ...string) string {
	r.t.Helper()
	out, err := r.Try(args...)
	if err != nil {
		r.t.Fatalf("git %v: %v\n%s", args, err, out)
	}
	return out
}

// Try is Git for a command that may fail.
func (r *Repo) Try(args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "git", append([]string{"-C", r.Dir}, args...)...)
	ownTree(cmd)
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.CombinedOutput()
	return strings.TrimSpace(string(out)), err
}

func (r *Repo) Write(name, body string) {
	r.t.Helper()
	path := filepath.Join(r.Dir, filepath.FromSlash(name))
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
}

func (r *Repo) Commit(message string) string {
	r.t.Helper()
	r.Git("add", "--all")
	r.Git("commit", "-qm", message)
	return r.Git("rev-parse", "HEAD")
}

// Program is a shell command that leaves a marker and passes its input on.
func (r *Repo) Program() string {
	return "echo ran >> '" + filepath.ToSlash(r.markers) + "/ran'; cat"
}

// Script is a file holding a program that leaves a marker and succeeds.
func (r *Repo) Script(name string) string {
	r.t.Helper()
	path := filepath.Join(r.Dir, ".git", "scripts", name)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		r.t.Fatal(err)
	}
	body := "#!/bin/sh\necho " + name + " >> '" + filepath.ToSlash(r.markers) + "/ran'\nexit 0\n"
	if err := os.WriteFile(path, []byte(body), 0o755); err != nil {
		r.t.Fatal(err)
	}
	return filepath.ToSlash(path)
}

// Ran is what the programs left, and forgets it.
func (r *Repo) Ran() string {
	raw, _ := os.ReadFile(filepath.Join(r.markers, "ran"))
	_ = os.RemoveAll(filepath.Join(r.markers, "ran"))
	return strings.TrimSpace(string(raw))
}
