package credentialpaths

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func makeDirs(t *testing.T, dirs ...string) {
	t.Helper()
	for _, dir := range dirs {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

// linkTo makes a link to a folder: a junction on Windows.
func linkTo(t *testing.T, target, link string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, link); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", link, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink: %v %s", err, out)
	}
}

// Nothing here is written; the folders are scratch ones all the same.
func TestProjectReadOnlyFolders(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	in := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	home, program, app := in("people", "home"), in("programs", "Gormlin"), in("people", "home", "work", "app")
	venv, tool, linked := in("people", "home", "work", "venv"), in("people", "home", "work", "tool"), in("people", "home", "work", "linked")
	cache, data := in("people", "home", "cache"), in("people", "home", "data", "root")
	bin := in("bin")
	makeDirs(t, app, filepath.Join(program, "cef"), filepath.Join(venv, "bin"), filepath.Join(tool, "dist"), filepath.Join(linked, "node"), in("programs", "Other"), bin,
		filepath.Join(cache, "gormlin-runtimes"), filepath.Dir(data), in("scratch", "temp", "app"))
	for _, name := range []string{filepath.Join(linked, "node", "node"), filepath.Join(linked, "node", "node.exe"), filepath.Join(tool, "dist", "codex")} {
		if err := os.WriteFile(name, []byte("fixture"), 0o755); err != nil {
			t.Fatal(err)
		}
	}
	linkTo(t, filepath.Join(linked, "node"), filepath.Join(bin, "shims"))
	for link, target := range map[string]string{"to-program": program, "to-home": home, "to-app": app} {
		linkTo(t, target, in(link))
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	t.Setenv("LOCALAPPDATA", cache)
	t.Setenv("XDG_CACHE_HOME", cache)
	for _, name := range []string{"TEMP", "TMP", "TMPDIR"} {
		t.Setenv(name, in("scratch", "temp"))
	}
	t.Setenv("GORMLIN_WORKER_TEMP", "")
	// Git stays in reach: a machine with a system configuration needs it asked.
	git, err := exec.LookPath("git")
	if err != nil {
		t.Skip(err)
	}
	t.Setenv("PATH", strings.Join([]string{filepath.Join(venv, "bin"), filepath.Join(bin, "shims"), filepath.Dir(git)}, string(filepath.ListSeparator)))
	sources := Sources{ProgramDir: program, DataRoot: data, HostPrograms: func() []HostProgram {
		return []HostProgram{{Name: "Codex", Path: filepath.Join(tool, "dist", "codex")}}
	}}
	cases := map[string]string{
		app: "", in("to-app"): "", in("programs", "Other"): "", in("scratch", "temp", "app"): "",
		program: ReadOnlyProgramFolder, filepath.Join(program, "cef"): ReadOnlyProgramFolder, in("programs"): ReadOnlyProgramFolder,
		in("to-program"): ReadOnlyProgramFolder, filepath.Join(in("to-program"), "cef"): ReadOnlyProgramFolder,
		home: ReadOnlyHomeFolder, in("people"): ReadOnlyHomeFolder, in("to-home"): ReadOnlyHomeFolder,
		filepath.Join(cache, "gormlin-runtimes"): ReadOnlyProgramFolder, filepath.Dir(data): ReadOnlyProgramFolder,
		in("scratch"): ReadOnlyTempFolder, venv: ReadOnlySearchPath, linked: ReadOnlySearchPath, tool: ReadOnlyHostProgram,
	}
	if runtime.GOOS == "windows" {
		cases[strings.ToUpper(home)], cases[strings.ToUpper(program)], cases[strings.ToUpper(app)] = ReadOnlyHomeFolder, ReadOnlyProgramFolder, ""
	}
	for root, want := range cases {
		got := ""
		if why := ProjectReadOnly(root, sources); why != nil {
			got = why.Class
			t.Log(why.Message)
			for _, part := range []string{root, "Repository…", "Choose repository", "Full access"} {
				if !strings.Contains(why.Message, part) {
					t.Errorf("%s: the message lacks %q", root, part)
				}
			}
		}
		if got != want {
			t.Errorf("%s: %q, want %q", root, got, want)
		}
	}
	for root, want := range map[string]bool{home: true, app: false} {
		boundary, err := ProjectBoundary(root, nil, "agent:test", sources)
		if err != nil || (boundary.ReadOnly != nil) != want {
			t.Errorf("boundary of %s: %+v %v", root, boundary, err)
		}
	}
	// Gormlin lying loose in the home folder leaves the projects there alone.
	sources.ProgramDir = home
	if why := ProjectReadOnly(app, sources); why != nil {
		t.Errorf("Gormlin in the home folder: %s", why.Message)
	}
}
