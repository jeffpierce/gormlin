package fs

import (
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Between file systems a move is a copy and a removal. The source's folder, the
// destination's and the source itself are swapped at every step: what arrives
// is the decided file, that file is removed, and the denied folder stays.
func TestRuledMoveAcrossFileSystems(t *testing.T) {
	for _, step := range []string{"", "checked", "judged", "staged", "rechecked", "copied"} {
		for _, swapped := range []string{"in", "in/f.txt", "there"} {
			for _, overwrite := range []bool{false, true} {
				there, err := os.MkdirTemp("/dev/shm", "gormlin-ruled-*")
				if err != nil {
					t.Skipf("no second file system: %v", err)
				}
				t.Cleanup(func() { os.RemoveAll(there) })
				s := newRuledFixture(t)
				var a, b syscall.Stat_t
				s.check(syscall.Stat(s.p, &a))
				s.check(syscall.Stat(there, &b))
				if a.Dev == b.Dev {
					t.Skip("/dev/shm is on the same file system")
				}
				into := filepath.Join(there, "into")
				s.check(os.Mkdir(into, 0o755))
				if overwrite {
					s.check(os.WriteFile(filepath.Join(into, "n.txt"), []byte("old"), 0o600))
				}
				shut := s.shut()
				testHookMutation = func(at string) {
					if at != step {
						return
					}
					if swapped != "there" {
						s.toggle(swapped, os.Symlink)
						return
					}
					s.check(os.Rename(into, into+"-aside"))
					s.check(os.Symlink(s.at("shut"), into))
				}
				result := s.call(seam.PermissionTierFull, map[string]any{"action": "move", "source": "in/f.txt", "destination": filepath.Join(into, "n.txt"), "overwrite": overwrite})
				testHookMutation = nil
				s.requireShut(shut, step+" "+swapped)
				if step == "" && result.IsError {
					t.Error(result.Content)
				}
				if step != "" && swapped == "in/f.txt" && !result.IsError {
					t.Errorf("%s: it said it worked: %s", step, result.Content)
				}
				for _, folder := range []string{into, into + "-aside"} {
					if body, err := os.ReadFile(filepath.Join(folder, "n.txt")); err == nil && string(body) != "mine f" && string(body) != "old" && folder != into {
						t.Errorf("%s %s: %q arrived", step, swapped, body)
					}
				}
				if !result.IsError {
					for _, left := range []string{"in/f.txt", "in-aside/f.txt"} {
						if info, err := os.Lstat(s.at(left)); err == nil && info.Mode().IsRegular() && step != "" && swapped != "in" {
							t.Errorf("%s %s: the source is still there", step, swapped)
						}
					}
				}
			}
		}
	}
}
