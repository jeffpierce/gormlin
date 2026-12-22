package codex

import (
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestSelfStartGrantsOnlyTheRunningFile(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	place := func(parts ...string) string {
		path := filepath.Join(append([]string{base}, parts...)...)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o700); err != nil {
			t.Fatal(err)
		}
		return path
	}
	root := filepath.Join(base, "project")
	inHome, inProject, inKeys := place("home", ".codex", "packages", "bin", "codex"), place("project", "node_modules", "codex"), place("home", ".ssh", "codex")
	secret, swapped := place("home", ".ssh", "id"), filepath.Join(base, "home", "swapped")
	if err := os.Symlink(secret, swapped); err != nil {
		t.Skipf("links are not available: %v", err)
	}
	for _, test := range []struct{ name, file, granted, cause string }{
		{"below Codex's home", inHome, inHome, ""},
		{"in the project", inProject, "", ""},
		{"in a credential location", inKeys, "", "codex_in_protected_location"},
		{"replaced by a link", swapped, "", "codex_files_changed"},
		{"gone", filepath.Join(base, "home", "gone"), "", "codex_files_changed"},
		{"read as a pattern", place("home", "a[1]", "codex"), "", "codex_path_unusable"},
	} {
		t.Run(test.name, func(t *testing.T) {
			p := &projectThreadPolicy{log: slog.Default(), boundary: &seam.ProjectReadBoundary{Root: root,
				Denied: []seam.ProjectDeniedPath{{Path: filepath.Dir(secret), Class: "ssh_keys"}}}}
			filesystem := map[string]any{}
			failure := p.grantFiles(filesystem, []string{test.file})
			if test.cause != "" {
				if failure == nil || failure.UnderlyingCause.Type != test.cause || !strings.Contains(failure.Message, test.file) {
					t.Fatalf("want %s, got %v", test.cause, failure)
				}
			} else if failure != nil {
				t.Fatal(failure)
			}
			if len(filesystem) > 1 || (test.granted != "") != (filesystem[test.granted] == "read") {
				t.Fatalf("granted %v, want %q", filesystem, test.granted)
			}
		})
	}
}

// A real Codex, installed below a home folder the way people have it, runs
// Project commands there, and its sign-in file stays closed.
// GORMLIN_WITNESS_CODEX_NPM is the @openai/codex folder of an npm install;
// GORMLIN_WITNESS_CODEX_STANDALONE is the folder of an unpacked release.
func TestRealCodexStartsBelowTheHome(t *testing.T) {
	npm, standalone := os.Getenv("GORMLIN_WITNESS_CODEX_NPM"), os.Getenv("GORMLIN_WITNESS_CODEX_STANDALONE")
	if runtime.GOOS != "linux" || npm == "" || standalone == "" {
		t.Skip("set GORMLIN_WITNESS_CODEX_NPM and GORMLIN_WITNESS_CODEX_STANDALONE on Linux to run it")
	}
	npmHome := filepath.Join(".npm-global", "lib", "node_modules", "@openai", "codex")
	for _, test := range []struct{ name, from, to, start string }{
		{"npm script", npm, npmHome, "bin/codex.js"},
		{"npm script on an older Node", npm, npmHome, "bin/codex.js"},
		{"npm binary", npm, npmHome, "node_modules/@openai/codex-linux-*/vendor/*/bin/codex"},
		{"standalone below Codex's home", standalone, filepath.Join(".codex", "packages", "standalone", "releases", "one"), "bin/codex"},
	} {
		t.Run(test.name, func(t *testing.T) {
			home := scratchGitHome(t)
			installed := filepath.Join(home, test.to)
			if err := os.CopyFS(installed, os.DirFS(test.from)); err != nil {
				t.Fatal(err)
			}
			found, err := filepath.Glob(filepath.Join(installed, test.start))
			if err != nil || len(found) != 1 {
				t.Fatalf("no Codex in %s: %v %v", installed, found, err)
			}
			if strings.HasSuffix(test.name, "older Node") {
				// It has no execve, and keeps running beside Codex.
				script, err := os.ReadFile(found[0])
				old := strings.Replace(string(script), "typeof process.execve === \"function\"", "false", 1)
				if err != nil || old == string(script) || os.WriteFile(found[0], []byte(old), 0o700) != nil {
					t.Fatalf("the npm script is not the known one: %v", err)
				}
			}
			codexHome := filepath.Join(home, ".codex")
			if err := os.MkdirAll(codexHome, 0o700); err != nil {
				t.Fatal(err)
			}
			signIn := filepath.Join(codexHome, "auth.json")
			if err := os.WriteFile(signIn, []byte(`{"OPENAI_API_KEY":"fixture-sign-in"}`), 0o600); err != nil {
				t.Fatal(err)
			}
			root := filepath.Join(home, "work", "main")
			if err := os.MkdirAll(root, 0o700); err != nil {
				t.Fatal(err)
			}
			temp := t.TempDir()
			codex := startRealCodex(t, found[0], codexHome, append(os.Environ(), "TMPDIR="+temp))
			policy := codex.policy(t, root, credentialpaths.Sources{CodexHome: codexHome})
			if len(policy.selfStart) != 1 || !strings.HasPrefix(policy.selfStart[0], installed) {
				t.Fatalf("granted %v", policy.selfStart)
			}
			binary := policy.selfStart[0]
			out := codex.run(t, codex.thread(t, policy), "echo started > made.txt; cat made.txt", "cat "+signIn, "ls "+codexHome,
				"cat "+filepath.Join(filepath.Dir(filepath.Dir(binary)), "codex-package.json"), "chmod 700 "+binary, "cat "+filepath.Join(home, ".gitconfig"))
			if !strings.Contains(out[4], "Read-only file system") {
				t.Errorf("a command can change Codex: %s", out[4])
			}
			if !strings.Contains(out[0], "started") || strings.Contains(out[0], "execvp") {
				t.Errorf("a command did not run: %s", out[0])
			}
			// Listing the home shows only the places of what is granted or masked.
			for i, secret := range []string{"fixture-sign-in", "config.toml", "layoutVersion", "", "fixture-"} {
				if !strings.Contains(out[i+1], "exited with code") || i != 1 && strings.Contains(out[i+1], "code 0") || secret != "" && strings.Contains(out[i+1], secret) {
					t.Errorf("command %d reached outside the project: %s", i+1, out[i+1])
				}
			}
		})
	}
}
