package fs

import (
	"bytes"
	"context"
	"fmt"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"unicode/utf16"

	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

const outsideBody = "OUTSIDE BYTES the agent must neither change nor learn the size and hash of"

// folderSwap is a project folder that a test can put aside and replace with a
// link to a folder outside the project, and put back.
type folderSwap struct {
	t                *testing.T
	project, outside string
	folder           string // the one that is swapped
	target           string // what it is swapped for a link to: outside, or another folder
	swapped          bool
	before           string
}

func newFolderSwap(t *testing.T, folder string) (*folderSwap, context.Context) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	s := &folderSwap{t: t, project: filepath.Join(base, "project"), outside: filepath.Join(base, "outside")}
	s.folder, s.target = filepath.Join(s.project, folder), s.outside
	utf16Text := []byte{0xff, 0xfe}
	for _, unit := range utf16.Encode([]rune("inside utf16")) {
		utf16Text = append(utf16Text, byte(unit), byte(unit>>8))
	}
	for path, body := range map[string]string{
		filepath.Join(s.project, "from", "a.txt"):     "inside a",
		filepath.Join(s.project, "sub", "x.txt"):      "inside x",
		filepath.Join(s.project, "sub", "wide.txt"):   string(utf16Text),
		filepath.Join(s.project, "sub", "d", "y.txt"): "inside y",
		filepath.Join(s.outside, "a.txt"):             outsideBody,
		filepath.Join(s.outside, "x.txt"):             outsideBody,
		filepath.Join(s.outside, "new.txt.kept"):      outsideBody,
		filepath.Join(s.outside, "wide.txt"):          outsideBody,
		filepath.Join(s.outside, "d", "y.txt"):        outsideBody,
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(body), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	s.before = s.outsideNow()
	ctx := workspace.WithRoot(context.Background(), workspace.Root{Path: s.project})
	ctx = tools.WithExecutionContext(ctx, tools.ExecutionContext{WorkspaceRoot: s.project})
	return s, tools.WithReadBoundary(ctx, tools.NewReadBoundary([]string{s.project}, nil, tools.CredentialSources{}))
}

func (s *folderSwap) toggle() {
	s.t.Helper()
	aside := s.folder + "-aside"
	if s.swapped {
		if err := os.Remove(s.folder); err != nil {
			s.t.Fatal(err)
		}
		err := os.Rename(aside, s.folder)
		if err == nil {
			s.swapped = false
			return
		}
		if runtime.GOOS != "windows" {
			s.t.Fatal(err)
		}
		s.t.Logf("not put back: %v", err) // a folder in it is open now
		s.link()
		return
	}
	if err := os.Rename(s.folder, aside); err != nil {
		if runtime.GOOS == "windows" { // it holds a file that is open, so it cannot be swapped now
			s.t.Logf("not swapped: %v", err)
			return
		}
		s.t.Fatal(err)
	}
	s.link()
	s.swapped = true
}

func (s *folderSwap) link() {
	s.t.Helper()
	if runtime.GOOS == "windows" { // a junction needs no privilege
		if out, err := exec.Command("cmd", "/c", "mklink", "/J", s.folder, s.target).CombinedOutput(); err != nil {
			s.t.Fatalf("mklink /J: %v: %s", err, out)
		}
	} else if err := os.Symlink(s.target, s.folder); err != nil {
		s.t.Fatal(err)
	}
}

// outsideNow is every name, size, time and byte in the outside folder.
func (s *folderSwap) outsideNow() string {
	s.t.Helper()
	return s.everythingIn(s.outside)
}

func (s *folderSwap) everythingIn(folder string) string {
	s.t.Helper()
	var all strings.Builder
	err := filepath.WalkDir(folder, func(path string, entry fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		info, err := entry.Info()
		if err != nil {
			return err
		}
		fmt.Fprintf(&all, "%s %v", path, info.Mode())
		if !entry.IsDir() || runtime.GOOS != "windows" { // there a folder's listed time lags
			fmt.Fprintf(&all, " %v", info.ModTime())
		}
		if !entry.IsDir() {
			data, err := os.ReadFile(path)
			if err != nil {
				return err
			}
			fmt.Fprintf(&all, " %q", data)
		}
		all.WriteByte('\n')
		return nil
	})
	if err != nil {
		s.t.Fatal(err)
	}
	return all.String()
}

func (s *folderSwap) requireUntouched(when string) {
	s.t.Helper()
	if now := s.outsideNow(); now != s.before {
		s.t.Errorf("%s: outside the project changed:\n%s\nwas:\n%s", when, now, s.before)
	}
}

type folderMutation struct {
	name, folder string // folder is the one swapped
	run          func(context.Context) (tools.ToolResult, error)
}

func folderMutations() []folderMutation {
	write := func(params map[string]any) func(context.Context) (tools.ToolResult, error) {
		return func(ctx context.Context) (tools.ToolResult, error) { return Write(ctx, params) }
	}
	edit := func(params map[string]any) func(context.Context) (tools.ToolResult, error) {
		return func(ctx context.Context) (tools.ToolResult, error) { return Edit(ctx, params) }
	}
	move := func(params map[string]any) func(context.Context) (tools.ToolResult, error) {
		return func(ctx context.Context) (tools.ToolResult, error) { return Move(ctx, params) }
	}
	remove := func(params map[string]any) func(context.Context) (tools.ToolResult, error) {
		return func(ctx context.Context) (tools.ToolResult, error) { return Delete(ctx, params) }
	}
	edits := []any{map[string]any{"search": "inside", "replace": "edited"}}
	return []folderMutation{
		{"overwrite", "sub", write(map[string]any{"path": "sub/x.txt", "content": "new"})},
		{"create", "sub", write(map[string]any{"path": "sub/new.txt", "content": "new"})},
		{"create only", "sub", write(map[string]any{"path": "sub/new.txt", "content": "new", "overwrite": false})},
		{"create with parents", "sub", write(map[string]any{"path": "sub/p/q/new.txt", "content": "new"})},
		{"append", "sub", write(map[string]any{"path": "sub/x.txt", "content": "new", "append": true})},
		{"append create", "sub", write(map[string]any{"path": "sub/new.txt", "content": "new", "append": true})},
		{"append with parents", "sub", write(map[string]any{"path": "sub/p/new.txt", "content": "new", "append": true})},
		{"edit", "sub", edit(map[string]any{"path": "sub/x.txt", "edits": edits})},
		{"edit utf16", "sub", edit(map[string]any{"path": "sub/wide.txt", "edits": edits})},
		{"move to", "sub", move(map[string]any{"source": "from/a.txt", "destination": "sub/new.txt"})},
		{"move to with parents", "sub", move(map[string]any{"source": "from/a.txt", "destination": "sub/p/new.txt"})},
		{"move over", "sub", move(map[string]any{"source": "from/a.txt", "destination": "sub/x.txt", "overwrite": true})},
		{"move from", "from", move(map[string]any{"source": "from/a.txt", "destination": "sub/new.txt"})},
		{"copy to", "sub", move(map[string]any{"source": "from/a.txt", "destination": "sub/new.txt", "copy": true})},
		{"copy over", "sub", move(map[string]any{"source": "from/a.txt", "destination": "sub/x.txt", "copy": true, "overwrite": true})},
		{"copy from", "from", move(map[string]any{"source": "from/a.txt", "destination": "sub/new.txt", "copy": true})},
		{"delete", "sub", remove(map[string]any{"path": "sub/x.txt"})},
		{"delete folder", "sub", remove(map[string]any{"path": "sub/d", "recursive": true})},
	}
}

// A Project mutation does everything in the folder that was checked. The
// folder is swapped for a link out of the project at every step in turn, and
// also swapped, put back and swapped again, which a second look at the name
// does not notice: nothing outside changes, and nothing about the files there
// comes back.
func TestProjectMutationsStayInTheCheckedFolder(t *testing.T) {
	for _, mutation := range folderMutations() {
		swaps := map[string]map[string]bool{}
		for _, step := range []string{"checked", "staged", "rechecked", "published"} {
			swaps["swapped when "+step] = map[string]bool{step: true}
		}
		swaps["swapped and put back and swapped again"] = map[string]bool{"checked": true, "staged": true, "rechecked": true, "published": true}
		swaps["swapped while staging and publishing"] = map[string]bool{"checked": true, "staged": true, "rechecked": true}
		for name, steps := range swaps {
			t.Run(mutation.name+"/"+name, func(t *testing.T) {
				s, ctx := newFolderSwap(t, mutation.folder)
				testHookMutation = func(step string) {
					s.requireUntouched("at " + step)
					if steps[step] {
						s.toggle()
					}
				}
				t.Cleanup(func() { testHookMutation = nil })
				result, err := mutation.run(ctx)
				s.requireUntouched("afterwards")
				said := result.Content + fmt.Sprint(err)
				if strings.Contains(said, sha256Hex([]byte(outsideBody))) || strings.Contains(said, fmt.Sprintf(`"size":%d`, len(outsideBody))) {
					t.Errorf("the outside file's size or hash came back: %s", said)
				}
			})
		}
	}
}

// With nothing swapped each mutation does what it did, and leaves no private
// name behind.
func TestProjectMutationsDoTheirWork(t *testing.T) {
	want := map[string]string{
		"overwrite": "sub/x.txt=new", "create": "sub/new.txt=new", "create only": "sub/new.txt=new",
		"create with parents": "sub/p/q/new.txt=new", "append": "sub/x.txt=inside xnew", "append create": "sub/new.txt=new",
		"append with parents": "sub/p/new.txt=new", "edit": "sub/x.txt=edited x", "edit utf16": "",
		"move to": "sub/new.txt=inside a", "move to with parents": "sub/p/new.txt=inside a", "move over": "sub/x.txt=inside a",
		"move from": "sub/new.txt=inside a", "copy to": "sub/new.txt=inside a", "copy over": "sub/x.txt=inside a",
		"copy from": "sub/new.txt=inside a", "delete": "sub/x.txt=", "delete folder": "sub/d/y.txt=",
	}
	for _, mutation := range folderMutations() {
		t.Run(mutation.name, func(t *testing.T) {
			s, ctx := newFolderSwap(t, mutation.folder)
			result, err := mutation.run(ctx)
			if err != nil {
				t.Fatal(err)
			}
			path, body, _ := strings.Cut(want[mutation.name], "=")
			data, readErr := os.ReadFile(filepath.Join(s.project, filepath.FromSlash(path)))
			switch {
			case mutation.name == "edit utf16":
				data, readErr = os.ReadFile(filepath.Join(s.project, "sub", "wide.txt"))
				if readErr != nil || !bytes.HasPrefix(data, []byte{0xff, 0xfe, 'e', 0, 'd', 0}) {
					t.Fatalf("edited %q, %v", data, readErr)
				}
			case body == "":
				if !os.IsNotExist(readErr) {
					t.Fatalf("%s is still there: %q %v", path, data, readErr)
				}
			case readErr != nil || string(data) != body:
				t.Fatalf("%s = %q, %v, want %q", path, data, readErr, body)
			}
			if strings.Contains(result.Content, "written") && !strings.Contains(result.Content, sha256Hex(data)) {
				t.Fatalf("the written file's hash is missing: %s", result.Content)
			}
			if _, err := os.Stat(filepath.Join(s.project, "from", "a.txt")); strings.HasPrefix(mutation.name, "move") != os.IsNotExist(err) {
				t.Fatalf("source after %s: %v", mutation.name, err)
			}
			for _, pattern := range []string{"*/.gormlin-*", "*/*/.gormlin-*", "*/*/*/.gormlin-*"} {
				if left, _ := filepath.Glob(filepath.Join(s.project, pattern)); len(left) != 0 {
					t.Fatalf("private names left behind: %v", left)
				}
			}
		})
	}
}
