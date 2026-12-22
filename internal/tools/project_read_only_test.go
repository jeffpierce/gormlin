package tools_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// The file tools write nothing in a scratch program folder, inside or above it,
// or in a scratch home folder, by any name; they still read there. An ordinary
// project below the home folder is written as before, and Full mode everywhere.
func TestProjectFileWritesStayOutOfFoldersTheHostRunsFrom(t *testing.T) {
	base := t.TempDir()
	in := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	home, program, app := in("people", "home"), in("programs", "Gormlin"), in("people", "home", "work", "app")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	folders := map[string]string{"program": program, "inside program": filepath.Join(program, "cef"), "above program": in("programs"),
		"home": home, "above home": in("people")}
	for _, dir := range folders {
		writeFixtureFile(t, filepath.Join(dir, "file.txt"), "fixture text\n")
	}
	writeFixtureFile(t, filepath.Join(app, "file.txt"), "fixture text\n")
	for link, target := range map[string]string{"to-program": program, "to-home": home, "to-app": app} {
		err := error(nil)
		if runtime.GOOS != "windows" {
			err = os.Symlink(target, in(link))
		} else {
			err = exec.Command("cmd", "/c", "mklink", "/J", in(link), target).Run()
		}
		if err != nil {
			t.Fatal(err)
		}
	}
	folders["link to program"], folders["link to home"] = in("to-program"), in("to-home")
	writes := []map[string]any{
		{"action": "write", "path": "made.txt", "content": "made"},
		{"action": "write", "path": "file.txt", "content": "more", "append": true},
		{"action": "edit", "path": "file.txt", "edits": []any{map[string]any{"search": "fixture", "replace": "changed"}}},
		{"action": "move", "source": "file.txt", "destination": "moved.txt"},
		{"action": "delete", "path": "file.txt"},
	}
	at := func(root string) *readBoundaryFixture {
		f := newReadBoundaryFixture(t)
		t.Setenv("HOME", home) // the fixture sets its own
		t.Setenv("USERPROFILE", home)
		return f.withPolicy(root, tools.TierPolicy{ProgramDir: program, DataRoot: in("data")})
	}
	for name, root := range folders {
		f := at(root)
		for _, args := range writes {
			result := f.run(t, seam.PermissionTierProject, args)
			if !result.IsError || !strings.Contains(result.Content, "Project mode does not write in ") || !strings.Contains(result.Content, "Repository…") {
				t.Errorf("%s: %v was not refused as it should be: %s", name, args["action"], result.Content)
			}
		}
		requireReadServed(t, f.read(t, seam.PermissionTierProject, "file.txt"), "fixture text")
	}
	projects := map[string]string{"app": app}
	if runtime.GOOS != "windows" {
		projects["link to app"] = in("to-app") // Windows file tools write through no junction
	}
	for name, root := range projects {
		f := at(root)
		for _, args := range writes {
			writeFixtureFile(t, filepath.Join(app, "file.txt"), "fixture text\n")
			if result := f.run(t, seam.PermissionTierProject, args); result.IsError {
				t.Errorf("%s: %v: %s", name, args["action"], result.Content)
			}
			for _, made := range []string{"made.txt", "moved.txt"} {
				_ = os.Remove(filepath.Join(app, made))
			}
		}
	}
	if result := at(program).run(t, seam.PermissionTierFull, writes[0]); result.IsError {
		t.Errorf("Full mode: %s", result.Content)
	}
}
