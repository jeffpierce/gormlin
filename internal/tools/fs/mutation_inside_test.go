package fs

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/tools"
)

const otherBody = "ANOTHER FOLDER'S BYTES: inside the project, and not the folder that was checked"

// swapInside has the folder swapped for a link to another folder of the same
// project, where every name the mutations use exists too: both are allowed, so
// only which folder was checked tells them apart.
func (s *folderSwap) swapInside() {
	s.t.Helper()
	s.target = filepath.Join(s.project, "other")
	for _, name := range []string{"a.txt", "x.txt", "wide.txt", "new.txt.kept", "d/y.txt"} {
		path := filepath.Join(s.target, filepath.FromSlash(name))
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			s.t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(otherBody), 0o600); err != nil {
			s.t.Fatal(err)
		}
	}
}

// contents is every file and folder of the project and what the files hold,
// with a folder put aside under the name it had. A link is left out.
func (s *folderSwap) contents() map[string]string {
	s.t.Helper()
	all := map[string]string{}
	err := filepath.WalkDir(s.project, func(path string, entry os.DirEntry, err error) error {
		if err != nil || entry.Type()&(os.ModeSymlink|os.ModeIrregular) != 0 {
			return err
		}
		rel, err := filepath.Rel(s.project, path)
		if err != nil {
			return err
		}
		name := strings.Replace(filepath.ToSlash(rel), "-aside", "", 1)
		if entry.IsDir() {
			all[name+"/"] = ""
			return nil
		}
		data, err := os.ReadFile(path)
		all[name] = string(data)
		return err
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return all
}

func sameContents(a, b map[string]string) bool {
	if len(a) != len(b) {
		return false
	}
	for name, body := range a {
		if other, ok := b[name]; !ok || other != body {
			return false
		}
	}
	return true
}

// The folder is swapped, at each step in turn and at several, for another
// folder of the project, which the boundary allows as well. A mutation that
// succeeds did in the checked folder exactly what it does with nothing
// swapped; one that fails changed nothing anywhere.
func TestProjectMutationsLandInTheCheckedFolder(t *testing.T) {
	swaps := map[string][]string{
		"checked": {"checked"}, "staged": {"staged"}, "rechecked": {"rechecked"}, "published": {"published"},
		"back and again": {"checked", "staged", "rechecked", "published"},
		"while staging":  {"checked", "staged", "rechecked"},
		"copied":         {"copied"},
	}
	for _, mutation := range folderMutations() {
		want := func() map[string]string {
			s, ctx := newFolderSwap(t, mutation.folder)
			s.swapInside()
			if _, err := mutation.run(ctx); err != nil {
				t.Fatal(err)
			}
			return s.contents()
		}()
		for name, steps := range swaps {
			t.Run(mutation.name+"/"+name, func(t *testing.T) {
				s, ctx := newFolderSwap(t, mutation.folder)
				s.swapInside()
				before, other := s.contents(), s.everythingIn(s.target)
				testHookMutation = func(step string) {
					for _, at := range steps {
						if at == step {
							s.toggle()
						}
					}
				}
				t.Cleanup(func() { testHookMutation = nil })
				result, err := mutation.run(ctx)
				if now := s.everythingIn(s.target); now != other {
					t.Errorf("the other folder changed (%v):\n%s\nwas:\n%s", err, now, other)
				}
				s.requireUntouched("afterwards")
				now := s.contents()
				if err != nil && !sameContents(now, before) {
					t.Errorf("it failed (%v) and left %q, want %q", err, now, before)
				}
				if err == nil && !sameContents(now, want) {
					t.Errorf("it said it worked (%s) and left %q, want %q", result.Content, now, want)
				}
				if strings.Contains(result.Content, sha256Hex([]byte(otherBody))) {
					t.Errorf("the other file's hash came back: %s", result.Content)
				}
			})
		}
	}
}

// A link inside the project is still followed: an edit, an overwrite and a
// copy over it change the file it leads to, in that file's own folder.
func TestProjectChangesFollowALinkInsideTheProject(t *testing.T) {
	for name, run := range map[string]func(ctx context.Context) (tools.ToolResult, error){
		"edit": func(ctx context.Context) (tools.ToolResult, error) {
			return Edit(ctx, map[string]any{"path": "from/link.txt", "edits": []any{map[string]any{"search": "inside x", "replace": "inside a"}}})
		},
		"write": func(ctx context.Context) (tools.ToolResult, error) {
			return Write(ctx, map[string]any{"path": "from/link.txt", "content": "inside a"})
		},
		"copy": func(ctx context.Context) (tools.ToolResult, error) {
			return Move(ctx, map[string]any{"source": "from/a.txt", "destination": "from/link.txt", "copy": true, "overwrite": true})
		},
	} {
		t.Run(name, func(t *testing.T) {
			s, ctx := newFolderSwap(t, "sub")
			link := filepath.Join(s.project, "from", "link.txt")
			if err := os.Symlink(filepath.Join("..", "sub", "x.txt"), link); err != nil {
				t.Skipf("symlinks unavailable: %v", err)
			}
			if _, err := run(ctx); err != nil {
				t.Fatal(err)
			}
			if data, err := os.ReadFile(filepath.Join(s.project, "sub", "x.txt")); err != nil || string(data) != "inside a" {
				t.Errorf("the file the link leads to holds %q %v", data, err)
			}
			if target, err := os.Readlink(link); err != nil || target != filepath.Join("..", "sub", "x.txt") {
				t.Errorf("the link is now %q %v", target, err)
			}
		})
	}
}

// A search of one file reads it, and the ignore rules beside it, through the
// folder that holds it.
func TestProjectSearchOfOneFile(t *testing.T) {
	s, ctx := newFolderSwap(t, "sub")
	search := func(name string) string {
		t.Helper()
		result, err := Search(ctx, map[string]any{"pattern": "inside", "directory": filepath.Join(s.project, "sub", name)})
		if err != nil {
			t.Fatal(err)
		}
		return result.Content
	}
	if found := search("x.txt"); !strings.Contains(found, "inside x") {
		t.Errorf("found %s", found)
	}
	if err := os.WriteFile(filepath.Join(s.project, "sub", ".gitignore"), []byte("x.txt\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	if found := search("x.txt"); strings.Contains(found, "inside x") || !strings.Contains(found, "gitignored") {
		t.Errorf("the ignore rules beside the file were not read: %s", found)
	}
}
