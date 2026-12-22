package exec

import (
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (w *linuxWorld) deny(path string) {
	w.rules = append(w.rules, seam.PermissionRule{Agent: "*", Scope: "path:" + path, Subject: "fs.read", Level: seam.PermissionDeny})
}

// refused prepares a command that must not start because of a hard link, and
// checks what the person is told.
func (w *linuxWorld) refused(t *testing.T, protected, alias string) {
	t.Helper()
	prepared, err := w.tool.Prepare(projectTestContext(t, w.project), Params{Command: "/bin/sh", Args: []string{"-c", "cat " + alias}})
	if err == nil {
		prepared.Release()
		_, out := w.run(t, "cat "+alias)
		t.Fatalf("the command started; its output: %s", out)
	}
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "protected_file_has_other_name" {
		t.Fatalf("refused for another reason: %v", err)
	}
	t.Log(typed.Message)
	for _, part := range []string{`"` + protected + `"`, `"` + alias + `"`, "hard link", "Delete", "copy"} {
		if !strings.Contains(typed.Message, part) {
			t.Errorf("the refusal lacks %s", part)
		}
	}
	if strings.Contains(typed.Message, fixtureSecret) {
		t.Error("the refusal shows what is in the file")
	}
}

func hardLink(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Link(from, to); err != nil {
		t.Fatal(err)
	}
}

// One command links a file, then a rule closes the file or its folder.
func TestProjectLinuxHardLinkMadeBeforeProtection(t *testing.T) {
	for name, denied := range map[string]string{"file": "s/k", "folder": "s", "folder closed by the command": "s"} {
		t.Run(name, func(t *testing.T) {
			w := newLinuxWorld(t)
			secret, alias := filepath.Join(w.project, "s", "k"), filepath.Join(w.project, "alias")
			w.file(t, secret, "not yet")
			script := "ln s/k alias"
			if strings.Contains(name, "by the command") {
				script += "; chmod 0311 s"
			}
			if code, out := w.run(t, script); code != 0 {
				t.Fatal(out)
			}
			w.deny(filepath.Join(w.project, denied))
			w.file(t, secret, fixtureSecret)
			if strings.Contains(name, "by the command") {
				_, err := w.tool.Prepare(projectTestContext(t, w.project), Params{Command: "/bin/cat", Args: []string{"alias"}})
				var typed seam.TypedError
				if !errors.As(err, &typed) || typed.UnderlyingCause.Type != "protected_file_names_unproven" {
					t.Fatalf("a folder that cannot be listed: %v", err)
				}
				t.Log(typed.Message)
				if err := os.Chmod(filepath.Join(w.project, "s"), 0o700); err != nil {
					t.Fatal(err)
				}
				return
			}
			w.refused(t, secret, alias)
			// The advice works.
			if err := os.Remove(alias); err != nil {
				t.Fatal(err)
			}
			if _, out := w.run(t, "true"+findSecret); strings.Contains(out, fixtureSecret) {
				t.Errorf("read after the link was gone: %s", out)
			}
		})
	}
}

// The other name can be in a folder commands only read, and the protected file
// outside everything they may read.
func TestProjectLinuxHardLinkInAddedFolder(t *testing.T) {
	w := newLinuxWorld(t)
	secret, alias := filepath.Join(w.base, "home", "sa.json"), filepath.Join(w.added, "deep", "alias")
	w.file(t, secret, fixtureSecret)
	hardLink(t, secret, alias)
	w.denied = []string{secret}
	w.refused(t, secret, alias)
}

// Files with several names are common; only a protected one with a name in
// reach stops a command.
func TestProjectLinuxOrdinaryHardLinksLaunch(t *testing.T) {
	w := newLinuxWorld(t)
	store := filepath.Join(w.base, "pnpm-store", "index.js")
	w.file(t, store, "ordinary")
	for _, name := range []string{"a", "b"} {
		hardLink(t, store, filepath.Join(w.project, "node_modules", name, "index.js"))
	}
	secrets := filepath.Join(w.project, "s")
	w.file(t, filepath.Join(secrets, "k"), fixtureSecret)
	hardLink(t, filepath.Join(secrets, "k"), filepath.Join(secrets, "deep", "k.lock"))
	w.file(t, filepath.Join(secrets, "backed-up"), fixtureSecret)
	hardLink(t, filepath.Join(secrets, "backed-up"), filepath.Join(w.base, "backup", "k"))
	w.deny(secrets)
	for range 2 {
		started := time.Now()
		code, out := w.run(t, "cat node_modules/a/index.js node_modules/b/index.js"+findSecret)
		t.Logf("took %s", time.Since(started))
		if code != 0 || out != "ordinaryordinary" {
			t.Fatalf("exit %d: %s", code, out)
		}
	}
}
