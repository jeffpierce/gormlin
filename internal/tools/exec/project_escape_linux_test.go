package exec

import (
	"context"
	"io"
	"log/slog"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// linuxWorld is a project with places a Project command must not reach, run
// through the real Prepare and job launcher.
type linuxWorld struct {
	base, project, added string
	denied               []string
	rules                []seam.PermissionRule
	tool                 *Tool
	launcher             *jobprocess.Launcher
}

const fixtureSecret = "fixture-secret"

func newLinuxWorld(t *testing.T) *linuxWorld {
	t.Helper()
	if _, err := exec.LookPath("bwrap"); err != nil {
		t.Skip("requires bubblewrap")
	}
	base := t.TempDir()
	w := &linuxWorld{base: base, project: filepath.Join(base, "project"), added: filepath.Join(base, "added"),
		launcher: jobprocess.NewWithLogger(slog.New(slog.NewTextHandler(io.Discard, nil)))}
	w.file(t, filepath.Join(w.project, "main.txt"), "ordinary")
	w.file(t, filepath.Join(w.added, "granted.txt"), "ordinary")
	w.rules = []seam.PermissionRule{{Agent: "agent:test", Scope: "path:" + w.added, Subject: "fs.read", Level: seam.PermissionAlwaysAllow}}
	w.tool = projectTool(base, slog.New(slog.NewTextHandler(io.Discard, nil)), func(_ context.Context, root string, agent seam.OpaqueID) (*seam.ProjectReadBoundary, error) {
		return credentialpaths.ProjectBoundary(root, w.rules, agent, credentialpaths.Sources{EnrolledFiles: func() ([]string, error) { return w.denied, nil }})
	})
	return w
}

func (w *linuxWorld) file(t *testing.T, path, body string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}
}

// start launches one shell script; the returned function waits for its end
// and gives its exit code and output.
func (w *linuxWorld) start(t *testing.T, script string) (seam.JobProcess, func() (int64, string)) {
	t.Helper()
	ctx := projectTestContext(t, w.project)
	prepared, err := w.tool.Prepare(ctx, Params{Command: "/bin/sh", Args: []string{"-c", script}})
	if err != nil {
		t.Fatalf("prepare: %v", err)
	}
	var mu sync.Mutex
	var output strings.Builder
	process, err := w.launcher.Start(ctx, prepared.Spec, func(_ seam.JobOutputSource, data []byte) {
		mu.Lock()
		defer mu.Unlock()
		output.Write(data)
	})
	if err != nil {
		prepared.Release()
		t.Fatal(err)
	}
	return process, func() (int64, string) {
		t.Helper()
		defer prepared.Release()
		defer process.Close()
		exit, err := process.Wait(ctx)
		mu.Lock()
		defer mu.Unlock()
		if err != nil || exit.RootExitCode == nil {
			t.Fatalf("wait: %+v, %v, output %s", exit, err, output.String())
		}
		return *exit.RootExitCode, strings.TrimSpace(output.String())
	}
}

func (w *linuxWorld) run(t *testing.T, script string) (int64, string) {
	t.Helper()
	_, wait := w.start(t, script)
	return wait()
}

const findSecret = "\ngrep -rs " + fixtureSecret + " . && echo LEAKED; true"

func TestProjectLinuxProtectedPlacesCannotBeMoved(t *testing.T) {
	for name, script := range map[string]string{
		"rename the folder":        "mv secrets s2",
		"rename a folder above":    "mv secrets/deep secrets/d2; mv secrets/deep d2",
		"exchange the folder":      "mkdir other; python3 -c \"import ctypes; ctypes.CDLL(None).renameat2(-100,b'other',-100,b'secrets',2)\"",
		"rename the file":          "mv secrets/deep/sa.json copy.json",
		"replace the file":         "echo x > n; mv -f n secrets/deep/sa.json; rm -f secrets/deep/sa.json",
		"hard link the file":       "ln secrets/deep/sa.json copy.json",
		"remove the folder":        "rm -rf secrets",
		"replace it with a link":   "rm -rf secrets; mkdir open; ln -s open secrets",
		"unmount the cover":        "umount secrets/deep/sa.json; umount -l secrets",
		"rename in a user sandbox": "unshare -Urm sh -c 'umount -l secrets/deep/sa.json; mv secrets s2'",
	} {
		t.Run(name, func(t *testing.T) {
			w := newLinuxWorld(t)
			secret := filepath.Join(w.project, "secrets", "deep", "sa.json")
			w.file(t, secret, fixtureSecret)
			t.Setenv("GOOGLE_APPLICATION_CREDENTIALS", secret)
			_, first := w.run(t, script+findSecret)
			_, second := w.run(t, "true"+findSecret)
			t.Logf("first: %s\nsecond: %s", first, second)
			if strings.Contains(first+second, fixtureSecret) {
				t.Error("a command read the protected file")
			}
			if data, err := os.ReadFile(secret); err != nil || string(data) != fixtureSecret {
				t.Errorf("the protected file is no longer in its place: %q %v", data, err)
			}
		})
	}
}

// The folders above a protected place are ordinary folders otherwise.
func TestProjectLinuxFoldersAboveProtectedPlacesWork(t *testing.T) {
	w := newLinuxWorld(t)
	w.file(t, filepath.Join(w.project, "secrets", "deep", "sa.json"), fixtureSecret)
	w.file(t, filepath.Join(w.project, "secrets", "notes.txt"), "old")
	w.denied = []string{filepath.Join(w.project, "secrets", "deep", "sa.json")}
	code, out := w.run(t, `set -e
echo new > secrets/notes.txt; echo a > secrets/a; mv secrets/a secrets/b; ln secrets/b secrets/c; rm secrets/b
mkdir secrets/deep/sub; echo d > secrets/deep/sub/d; mv secrets/deep/sub secrets/moved; mv secrets/moved out; cat out/d
mv secrets/notes.txt notes.txt; rm -r out; ls -A secrets secrets/deep
git init -q .; git add main.txt notes.txt secrets/c; git -c user.name=T -c user.email=t@t commit -qm one; git log --oneline`)
	t.Log(out)
	if code != 0 || !strings.Contains(out, "one") {
		t.Fatalf("exit %d", code)
	}
	if data, err := os.ReadFile(filepath.Join(w.project, "notes.txt")); err != nil || string(data) != "new\n" {
		t.Fatalf("notes: %q %v", data, err)
	}
}

// A place that is not there yet stays closed while a command runs, whatever
// the command puts there first, and nothing of the cover stays behind.
func TestProjectLinuxProtectedPlaceNotThereYet(t *testing.T) {
	for name, prepare := range map[string]string{
		"nothing": "true",
		"link":    "mkdir open; ln -s ../open later/deep; ln -s open later; ln -s open/k top.json",
		"file":    "mkdir -p later/deep; echo x > later/deep/sa.json; echo x > top.json; ln later/deep/sa.json one; ln top.json two",
		"move":    "mkdir -p later/deep; mv later moved",
	} {
		t.Run(name, func(t *testing.T) {
			w := newLinuxWorld(t)
			later, top := filepath.Join(w.project, "later", "deep", "sa.json"), filepath.Join(w.project, "top.json")
			granted := filepath.Join(w.added, "keys", "sa.json")
			w.denied = []string{later, top, granted}
			_, wait := w.start(t, prepare+" 2>/dev/null\necho > ready\nuntil [ -e go ]; do sleep 0.05; done"+findSecret+"\ngrep -rs "+fixtureSecret+" "+w.added+" && echo LEAKED")
			waitForFile(t, filepath.Join(w.project, "ready"))
			// What a sign-in tool does while the command runs. It may fail.
			for _, path := range []string{later, top, granted} {
				_ = os.MkdirAll(filepath.Dir(path), 0o700)
				err := os.WriteFile(path, []byte(fixtureSecret), 0o600)
				t.Logf("written while the command runs: %s: %v", path, err)
			}
			w.file(t, filepath.Join(w.project, "go"), "")
			_, first := wait()
			_, second := w.run(t, "true"+findSecret)
			if strings.Contains(first+second, fixtureSecret) {
				t.Errorf("a command read the protected file: %s / %s", first, second)
			}
			if name == "nothing" {
				if _, err := os.Lstat(top); err == nil {
					t.Error("the folder that held the place stayed in the project")
				}
			}
		})
	}
}

func waitForFile(t *testing.T, path string) {
	t.Helper()
	for range 400 {
		if _, err := os.Stat(path); err == nil {
			return
		}
		time.Sleep(25 * time.Millisecond)
	}
	t.Fatalf("%s did not appear", path)
}
