package tools

import (
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// The folder that moves becomes the way to a credential location after it was
// checked, just before the rename. The move is undone.
func TestProjectMoveUndoesACredentialLocationThatCameUnderIt(t *testing.T) {
	for name, overwrite := range map[string]bool{"new name": false, "overwrite": true} {
		t.Run(name, func(t *testing.T) {
			home, err := filepath.EvalSymlinks(t.TempDir())
			if err != nil {
				t.Fatal(err)
			}
			t.Setenv("HOME", home)
			t.Setenv("USERPROFILE", home)
			config, plain := filepath.Join(home, ".config"), filepath.Join(home, "plain")
			writeTestFile(t, filepath.Join(config, "gh", "hosts.yml"), "KEY")
			writeTestFile(t, filepath.Join(plain, "note"), "note")
			boundary := NewReadBoundary([]string{home}, nil, CredentialSources{})
			real := localFS.stat
			t.Cleanup(func() { localFS.stat = real })
			swapped := false
			localFS.stat = func(path string) (fs.FileInfo, error) {
				info, err := real(path)
				if path == filepath.Join(config, "gh") && !swapped {
					swapped = true
					for _, step := range [][2]string{{filepath.Join(config, "gh"), filepath.Join(plain, "gh")}, {config, config + ".aside"}} {
						if err := os.Rename(step[0], step[1]); err != nil {
							t.Fatal(err)
						}
					}
					if runtime.GOOS == "windows" {
						if out, err := exec.Command("cmd", "/c", "mklink", "/J", config, plain).CombinedOutput(); err != nil {
							t.Fatalf("%v: %s", err, out)
						}
					} else if err := os.Symlink(plain, config); err != nil {
						t.Fatal(err)
					}
				}
				return info, err
			}
			verdict, err := moveThrough(boundary, plain, filepath.Join(home, "moved"), overwrite)
			if err != nil || verdict.Allowed || verdict.Rule != ReadRuleCredential || !swapped {
				t.Fatalf("%+v %v swapped=%t", verdict, err, swapped)
			}
			t.Log(verdict.Cause)
			requireFile(t, filepath.Join(plain, "gh", "hosts.yml"), "KEY")
			if _, err := os.Lstat(filepath.Join(home, "moved")); !os.IsNotExist(err) {
				t.Fatalf("the destination exists: %v", err)
			}
		})
	}
}
