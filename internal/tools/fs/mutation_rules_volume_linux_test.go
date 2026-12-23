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

// A link moved to another file system arrives as a copy of what it leads to, so
// the rules decide about that as well: those on moving and those on reading.
func TestRuledMoveOfALinkAcrossFileSystems(t *testing.T) {
	for _, subject := range []string{"fs", "fs.move", "fs.read"} {
		t.Run(subject, func(t *testing.T) { movesALinkAcrossFileSystems(t, subject) })
	}
}

func movesALinkAcrossFileSystems(t *testing.T, subject string) {
	for _, tier := range []seam.PermissionTier{seam.PermissionTierProject, seam.PermissionTierFull} {
		there, err := os.MkdirTemp("/dev/shm", "gormlin-ruled-*")
		if err != nil {
			t.Skipf("no second file system: %v", err)
		}
		t.Cleanup(func() { os.RemoveAll(there) })
		s := newRuledFixture(t)
		s.rules = nil
		s.rule(subject, "shut", seam.PermissionDeny)
		var a, b syscall.Stat_t
		s.check(syscall.Stat(s.p, &a))
		s.check(syscall.Stat(there, &b))
		if a.Dev == b.Dev {
			t.Skip("/dev/shm is on the same file system")
		}
		into := there
		if tier == seam.PermissionTierProject { // another file system inside the project
			if err := syscall.Mount(there, s.at("src/z"), "", syscall.MS_BIND, ""); err != nil {
				t.Logf("project: %v", err)
				continue
			}
			t.Cleanup(func() { _ = syscall.Unmount(s.at("src/z"), 0) })
			into = s.at("src/z")
		}
		s.linkFile("shut/f.txt", "in/shut.txt")
		s.linkFile("in/f.txt", "in/needed.txt")
		for _, name := range []string{"shut.txt", "needed.txt"} {
			if name == "needed.txt" { // no rule needs a link before
				s.rule(subject, "in/needed.txt", seam.PermissionDeny)
			}
			result := s.call(tier, map[string]any{"action": "move", "source": "in/" + name, "destination": filepath.Join(into, name)})
			if left, _ := os.ReadDir(there); !result.IsError || len(left) != 0 {
				t.Errorf("%s: %s was copied, %v: %s", tier, name, left, result.Content)
			}
			if _, err := os.Readlink(s.at("in/" + name)); err != nil {
				t.Errorf("%s: %v", tier, err)
			}
		}
		s.linkFile("src/s.txt", "src/open.txt")
		result := s.call(tier, map[string]any{"action": "move", "source": "src/open.txt", "destination": filepath.Join(into, "open.txt")})
		if body, _ := os.ReadFile(filepath.Join(there, "open.txt")); result.IsError || string(body) != "mine s" {
			t.Errorf("%s: %q arrived: %s", tier, body, result.Content)
		}
	}
}
