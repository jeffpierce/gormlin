package fs

import (
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"syscall"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

// A Project-mode move between file systems still copies and then removes the
// source, with and without a file in the way.
func TestProjectMoveAcrossFileSystems(t *testing.T) {
	here := t.TempDir()
	there, err := os.MkdirTemp("/dev/shm", "gormlin-move-*")
	if err != nil {
		t.Skipf("no second file system: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(there) })
	device := func(path string) uint64 {
		var stat syscall.Stat_t
		if err := syscall.Stat(path, &stat); err != nil {
			t.Fatal(err)
		}
		return uint64(stat.Dev)
	}
	if device(here) == device(there) {
		t.Skip("/dev/shm is on the same file system")
	}
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{here, there}, nil, tools.CredentialSources{}))
	for _, overwrite := range []bool{false, true} {
		source, destination := filepath.Join(here, "a.txt"), filepath.Join(there, "b.txt")
		if err := os.WriteFile(source, []byte("moved"), 0o600); err != nil {
			t.Fatal(err)
		}
		result, err := Move(ctx, map[string]any{"source": source, "destination": destination, "overwrite": overwrite})
		if err != nil || result.IsError {
			t.Fatalf("overwrite=%t: %+v %v", overwrite, result, err)
		}
		if data, err := os.ReadFile(destination); err != nil || string(data) != "moved" {
			t.Fatalf("destination: %q %v", data, err)
		}
		if left, _ := os.ReadDir(here); len(left) != 0 {
			t.Fatalf("left in the source folder: %v", left)
		}
	}
}

// The source's folder is swapped for a link out of the project once the copy
// is in place: the source that was copied is retired in the folder that was
// checked, and the outside file of its name is not even renamed for a moment.
func TestProjectMoveAcrossFileSystemsRetiresTheCheckedSource(t *testing.T) {
	there, err := os.MkdirTemp("/dev/shm", "gormlin-move-*")
	if err != nil {
		t.Skipf("no second file system: %v", err)
	}
	t.Cleanup(func() { os.RemoveAll(there) })
	s, _ := newFolderSwap(t, "from")
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{s.project, there}, nil, tools.CredentialSources{}))
	copied := false
	testHookMutation = func(step string) {
		if step == "copied" {
			copied = true
			s.toggle()
		}
	}
	t.Cleanup(func() { testHookMutation = nil })
	destination := filepath.Join(there, "b.txt")
	_, err = Move(workspace.WithRoot(ctx, workspace.Root{Path: s.project}), map[string]any{"source": filepath.Join(s.project, "from", "a.txt"), "destination": destination})
	if !copied {
		t.Skip("/dev/shm is on the same file system")
	}
	if err != nil {
		t.Fatal(err)
	}
	s.requireUntouched("afterwards")
	if data, err := os.ReadFile(destination); err != nil || string(data) != "inside a" {
		t.Fatalf("destination: %q %v", data, err)
	}
	if left, _ := os.ReadDir(filepath.Join(s.project, "from-aside")); len(left) != 0 {
		t.Fatalf("left in the source folder: %v", left)
	}
}

// Between file systems a move is a copy and a removal. Whichever folder is
// swapped for another allowed one, at whichever step, what arrives in the
// checked folder is the checked file, and that file is the one removed.
func TestProjectMoveAcrossFileSystemsStaysWithWhatWasChecked(t *testing.T) {
	for _, swapped := range []string{"source folder", "destination folder", "source file"} {
		for _, step := range []string{"checked", "staged", "rechecked", "copied"} {
			for _, overwrite := range []bool{false, true} {
				t.Run(fmt.Sprintf("%s/%s/overwrite=%t", swapped, step, overwrite), func(t *testing.T) {
					there, err := os.MkdirTemp("/dev/shm", "gormlin-move-*")
					if err != nil {
						t.Skipf("no second file system: %v", err)
					}
					t.Cleanup(func() { os.RemoveAll(there) })
					s, _ := newFolderSwap(t, "from")
					s.swapInside()
					into, other := filepath.Join(there, "into"), filepath.Join(there, "other")
					write := func(path, body string) {
						t.Helper()
						if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o600)); err != nil {
							t.Fatal(err)
						}
					}
					write(filepath.Join(into, "kept.txt"), "kept")
					write(filepath.Join(other, "kept.txt"), otherBody)
					if overwrite {
						write(filepath.Join(into, "b.txt"), "old")
						write(filepath.Join(other, "b.txt"), otherBody)
					}
					ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{s.project, there}, nil, tools.CredentialSources{}))
					others := s.everythingIn(s.target) + s.everythingIn(other)
					source, destination := filepath.Join(s.folder, "a.txt"), filepath.Join(into, "b.txt")
					copied, done := false, false
					testHookMutation = func(at string) {
						copied = copied || at == "staged"
						if at != step || done {
							return
						}
						done = true
						switch swapped {
						case "source folder":
							s.toggle()
						case "source file":
							if err := os.Rename(source, source+".kept"); err != nil {
								t.Fatal(err)
							}
							write(source, "SWAPPED IN")
						default:
							if err := errors.Join(os.Rename(into, into+"-aside"), os.Symlink(other, into)); err != nil {
								t.Fatal(err)
							}
						}
					}
					t.Cleanup(func() { testHookMutation = nil })
					_, err = Move(workspace.WithRoot(ctx, workspace.Root{Path: s.project}), map[string]any{"source": source, "destination": destination, "overwrite": overwrite})
					testHookMutation = nil
					if !copied && err == nil {
						t.Skip("/dev/shm is on the same file system")
					}
					if now := s.everythingIn(s.target) + s.everythingIn(other); now != others {
						t.Errorf("another folder changed (%v):\n%s\nwas:\n%s", err, now, others)
					}
					read := func(path string) string {
						data, _ := os.ReadFile(path)
						return string(data)
					}
					// checkedIn is the folder that was checked, under the name it has now.
					checkedIn := func(folder string) string {
						if _, err := os.Stat(folder + "-aside"); err == nil {
							return folder + "-aside"
						}
						return folder
					}
					arrived, left := read(filepath.Join(checkedIn(into), "b.txt")), read(filepath.Join(checkedIn(s.folder), "a.txt"))
					if swapped == "source file" {
						left = read(source + ".kept")
					}
					old := map[bool]string{true: "old"}[overwrite]
					switch {
					case err == nil && (arrived != "inside a" || left != ""):
						t.Errorf("it said it worked; the destination holds %q and the source %q", arrived, left)
					case err != nil && left != "inside a":
						t.Errorf("it failed (%v) and the source holds %q", err, left)
					case err != nil && step != "copied" && step != "rechecked" && arrived != old:
						t.Errorf("it failed (%v) before it published, and the destination holds %q, want %q", err, arrived, old)
					}
					if swapped == "source file" && read(source) != "SWAPPED IN" {
						t.Errorf("the file swapped in was removed or moved: %q", read(source))
					}
				})
			}
		}
	}
}
