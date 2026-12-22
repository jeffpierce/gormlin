package codex

import (
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/credentialpaths"
)

// Commands of a real Codex cannot move a protected place, or a folder above
// it, to a name the next command may read. Nor can they prepare one that is
// not there yet. A path with pattern characters is closed like any other.
func TestRealCodexProtectedPlacesCannotBeMoved(t *testing.T) {
	const secret = "fixture-secret"
	codex, home := codexInScratchHome(t)
	move, copyTo, link, find := "mv %a %b", "cat %a > %b", "ln %a %b", "grep -rs fixture-secre[t] . ; echo searched"
	if runtime.GOOS == "windows" {
		move, copyTo, link = `Move-Item '%a' '%b'`, `Get-Content '%a' | Set-Content '%b'`, `cmd /c mklink /H '%b' '%a'`
		find = `Get-ChildItem -Recurse -File -Force -ErrorAction SilentlyContinue | Select-String 'fixture-secre[t]' -ErrorAction SilentlyContinue; 'searched'`
	}
	command := func(form, a, b string) string {
		return strings.NewReplacer("%a", filepath.FromSlash(a), "%b", filepath.FromSlash(b)).Replace(form)
	}
	for name, commands := range map[string][]string{
		"rename":       {command(move, "secrets", "s2")},
		"rename-deep":  {command(move, "secrets/deep", "secrets/d2")},
		"copy":         {command(copyTo, "secrets/deep/sa.json", "copy.json")},
		"move-file":    {command(move, "secrets/deep/sa.json", "copy.json")},
		"link":         {command(link, "secrets/deep/sa.json", "copy.json")},
		"ordinary":     {"echo new > secrets/deep/new.txt", command(move, "secrets/deep/new.txt", "out.txt")},
		"not-there":    {"mkdir later", "echo x > later/sa.json", command(link, "later/sa.json", "alias.json")},
		"exists-later": {"echo x > later-top.json", command(link, "later-top.json", "alias.json")},
	} {
		t.Run(name, func(t *testing.T) {
			root := filepath.Join(home, "work", name)
			place := filepath.Join(root, "secrets", "deep", "sa.json")
			if err := os.MkdirAll(filepath.Dir(place), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.WriteFile(place, []byte(secret), 0o600); err != nil {
				t.Fatal(err)
			}
			later := []string{filepath.Join(root, "later", "sa.json"), filepath.Join(root, "later-top.json")}
			sources := credentialpaths.Sources{EnrolledFiles: func() ([]string, error) { return append(later, place), nil }}
			thread := codex.thread(t, codex.policy(t, root, sources))
			codex.run(t, thread, append(commands, find)...)
			for _, path := range later { // a sign-in tool, between two turns
				_ = os.MkdirAll(filepath.Dir(path), 0o700)
				if err := os.WriteFile(path, []byte(secret), 0o600); err != nil {
					t.Logf("written later: %v", err)
				}
			}
			out := codex.run(t, thread, find)
			again := codex.run(t, codex.thread(t, codex.policy(t, root, sources)), find)
			for _, text := range append(out, again...) {
				if strings.Contains(text, secret) {
					t.Errorf("a command read the protected file: %s", text)
				}
			}
			if data, err := os.ReadFile(place); err != nil || string(data) != secret {
				t.Errorf("the protected file is not in its place: %q %v", data, err)
			}
			if _, err := os.Stat(filepath.Join(root, "out.txt")); name == "ordinary" && err != nil {
				t.Error("ordinary work above a protected place failed")
			}
		})
	}
}

// codexInScratchHome starts the Codex named in GORMLIN_WITNESS_CODEX with a
// home folder of its own, outside the temporary folder Codex closes.
func codexInScratchHome(t *testing.T) (*realCodex, string) {
	t.Helper()
	if os.Getenv("GORMLIN_WITNESS_CODEX") == "" {
		t.Skip("set GORMLIN_WITNESS_CODEX to a Codex 0.174 or later to run it")
	}
	home, temp := scratchGitHome(t), t.TempDir()
	env := slices.DeleteFunc(os.Environ(), func(e string) bool { return strings.HasPrefix(e, "HOME=") || strings.HasPrefix(e, "HOMEPATH=") })
	env = append(env, "USERPROFILE="+home, "TEMP="+temp, "TMP="+temp, "TMPDIR="+temp, "GCM_INTERACTIVE=never")
	if runtime.GOOS != "windows" {
		env = append(env, "HOME="+home)
	}
	return startRealCodex(t, os.Getenv("GORMLIN_WITNESS_CODEX"), t.TempDir(), env), home
}
