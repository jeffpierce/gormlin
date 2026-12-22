package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

type fakeInfo struct {
	name string
	mode fs.FileMode
}

func (f fakeInfo) Name() string       { return f.name }
func (f fakeInfo) Size() int64        { return 0 }
func (f fakeInfo) Mode() fs.FileMode  { return f.mode }
func (f fakeInfo) ModTime() time.Time { return time.Time{} }
func (f fakeInfo) IsDir() bool        { return f.mode.IsDir() }
func (f fakeInfo) Sys() any           { return nil }

// fakeTree is a file system of entries and link targets reached only through
// folder handles, the way the walk reaches a real one. Every volume opened and
// every entry named through a handle is recorded, so a test can prove where
// the walk went, where it did not, and that it never named a path by more
// than one entry at a time.
type fakeTree struct {
	modes   map[string]fs.FileMode
	links   map[string]string
	volumes []string
	named   []string // every entry named through a handle: the handle's folder joined with the one name
	multi   []string // any name that was not a single entry
	open    int
}

type fakeDir struct {
	tree *fakeTree
	path string
}

func (t *fakeTree) ops() *hopOps {
	return &hopOps{
		openVolume: func(volume string) (hopDir, error) {
			t.volumes = append(t.volumes, volume)
			t.open++
			return &fakeDir{tree: t, path: volume + string(filepath.Separator)}, nil
		},
		isNetwork: func(p string) bool { return strings.HasPrefix(filepath.ToSlash(p), "/net/") },
	}
}

func (d *fakeDir) entry(name string) string {
	if name == "" || name == "." || name == ".." || strings.ContainsAny(name, `/\`) {
		d.tree.multi = append(d.tree.multi, name)
	}
	full := filepath.Join(d.path, name)
	d.tree.named = append(d.tree.named, full)
	return full
}

func (d *fakeDir) Lstat(name string) (fs.FileInfo, error) {
	mode, ok := d.tree.modes[d.entry(name)]
	if !ok {
		return nil, fs.ErrNotExist
	}
	return fakeInfo{name: name, mode: mode}, nil
}

func (d *fakeDir) Readlink(name string) (string, error) {
	if target, ok := d.tree.links[d.entry(name)]; ok {
		return target, nil
	}
	return "", errors.New("not a link")
}

func (d *fakeDir) OpenDir(name string, _ fs.FileInfo) (hopDir, error) {
	full := d.entry(name)
	if d.tree.modes[full]&fs.ModeDir == 0 {
		return nil, errors.New("not a folder")
	}
	d.tree.open++
	return &fakeDir{tree: d.tree, path: full}, nil
}

func (d *fakeDir) Open(name string) (*os.File, error) {
	d.entry(name)
	return nil, errors.New("the fake opens no files")
}

func (d *fakeDir) Final() (string, error) { return d.path, nil }

func (d *fakeDir) Close() error { d.tree.open--; return nil }

func root(parts ...string) string {
	return string(filepath.Separator) + filepath.Join(parts...)
}

func (t *fakeTree) assertHandleRelative(tb testing.TB) {
	tb.Helper()
	if len(t.multi) > 0 {
		tb.Fatalf("the walk named %q through a handle: every name must be one entry", t.multi)
	}
}

// A link whose target is a network location stops the walk before anything
// there is opened or even named: the network volume is never opened, and
// every read before the refusal named one entry of a folder already held open.
func TestWalkHopsRefusesAHopToTheNetworkWithoutContactingIt(t *testing.T) {
	tree := &fakeTree{
		modes: map[string]fs.FileMode{root("p"): fs.ModeDir, root("p", "share"): fs.ModeSymlink},
		links: map[string]string{root("p", "share"): "/net/host/share"},
	}
	end, err := walkHops(root("p", "share", "secret.txt"), tree.ops())
	if !errors.Is(err, ErrNetworkPath) {
		t.Fatalf("err=%v, want ErrNetworkPath", err)
	}
	if end.dir != nil {
		t.Fatal("a refused walk handed back an open folder")
	}
	for _, volume := range tree.volumes {
		if volume != "" {
			t.Fatalf("the walk opened volume %q", volume)
		}
	}
	for _, seen := range tree.named {
		if strings.HasPrefix(filepath.ToSlash(seen), "/net/") {
			t.Fatalf("the walk named %s on the network", seen)
		}
	}
	tree.assertHandleRelative(t)
	if tree.open != 0 {
		t.Fatalf("%d folder handles left open", tree.open)
	}
}

// Local links are followed one hop at a time, relative and absolute targets
// alike; a junction (an irregular entry with a target) is followed too; an
// irregular entry with no target (a cloud placeholder) is data in place. The
// walk ends holding the folder of the last entry, and every step named one
// entry through the folder before it.
func TestWalkHopsFollowsLocalLinksThroughHandles(t *testing.T) {
	tree := &fakeTree{
		modes: map[string]fs.FileMode{
			root("p"): fs.ModeDir, root("p", "rel"): fs.ModeSymlink, root("p", "real"): fs.ModeDir,
			root("p", "real", "junction"): fs.ModeIrregular, root("q"): fs.ModeDir, root("q", "cloud.txt"): fs.ModeIrregular,
		},
		links: map[string]string{root("p", "rel"): "real", root("p", "real", "junction"): root("q")},
	}
	end, err := walkHops(root("p", "rel", "junction", "cloud.txt"), tree.ops())
	if err != nil {
		t.Fatal(err)
	}
	if got := end.dir.(*fakeDir).path; got != root("q") || end.name != "cloud.txt" || len(end.missing) != 0 || end.path != root("q", "cloud.txt") {
		t.Fatalf("ended at %q / %q missing %q path %q", got, end.name, end.missing, end.path)
	}
	_ = end.dir.Close()
	tree.assertHandleRelative(t)
	if tree.open != 0 {
		t.Fatalf("%d folder handles left open", tree.open)
	}

	end, err = walkHops(root("p", "rel", "junction", "missing", "x"), tree.ops())
	if err != nil {
		t.Fatalf("a missing tail: %v", err)
	}
	if got := end.dir.(*fakeDir).path; got != root("q") || end.name != "" || strings.Join(end.missing, "/") != "missing/x" {
		t.Fatalf("ended at %q / %q missing %q", got, end.name, end.missing)
	}
	_ = end.dir.Close()

	end, err = walkHops(root("p", "rel"), tree.ops())
	if err != nil || end.dir.(*fakeDir).path != root("p", "real") || end.name != "" {
		t.Fatalf("a link to a folder: %+v err=%v", end, err)
	}
	_ = end.dir.Close()
}

// A symlink that cannot be read is an error, never taken by its name; a loop
// ends; a name below a file is an error.
func TestWalkHopsRefusesUnreadableLinksDanglingLinksAndLoops(t *testing.T) {
	tree := &fakeTree{modes: map[string]fs.FileMode{root("p"): fs.ModeDir, root("p", "bad"): fs.ModeSymlink,
		root("p", "loop"): fs.ModeSymlink, root("p", "dangling"): fs.ModeSymlink, root("p", "f"): 0},
		links: map[string]string{
			root("p", "loop"): root("p", "loop"), root("p", "dangling"): root("missing", "target"),
		}}
	for _, path := range []string{root("p", "bad", "x"), root("p", "loop"), root("p", "dangling", "x"), root("p", "f", "x")} {
		if _, err := walkHops(path, tree.ops()); err == nil {
			t.Fatalf("%s: walked", path)
		}
	}
	if tree.open != 0 {
		t.Fatalf("%d folder handles left open", tree.open)
	}
}

// The real walk, through os.Root, on this machine's file system: a relative
// link and an absolute one are followed, what is opened is the target, and a
// link the test calls a network location is refused by every entry point.
func TestLocalOpenFollowsRealLinksAndRefusesNetworkOnes(t *testing.T) {
	dir, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	mustMkdir(t, filepath.Join(dir, "real"))
	mustMkdir(t, filepath.Join(dir, "net"))
	if err := os.WriteFile(filepath.Join(dir, "real", "a.txt"), []byte("a"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "net", "secret.txt"), []byte("s"), 0o600); err != nil {
		t.Fatal(err)
	}
	mustSymlink(t, "real", filepath.Join(dir, "rel"))
	mustSymlink(t, filepath.Join(dir, "real"), filepath.Join(dir, "abs"))
	mustSymlink(t, filepath.Join(dir, "net"), filepath.Join(dir, "share"))
	ops := rootHops(func(p string) bool { return Within(p, filepath.Join(dir, "net")) })

	for _, link := range []string{"rel", "abs"} {
		file, err := openLocal(filepath.Join(dir, link, "a.txt"), ops)
		if err != nil {
			t.Fatalf("%s: %v", link, err)
		}
		final, err := FinalPath(file)
		_ = file.Close()
		if err == nil && final != filepath.Join(dir, "real", "a.txt") {
			t.Fatalf("%s opened %s", link, final)
		}
		resolved, err := resolveLocal(filepath.Join(dir, link, "a.txt"), ops)
		if err != nil || resolved != filepath.Join(dir, "real", "a.txt") {
			t.Fatalf("%s resolved %q err=%v", link, resolved, err)
		}
		info, err := statLocal(filepath.Join(dir, link), ops)
		if err != nil || !info.IsDir() {
			t.Fatalf("%s stat %v err=%v", link, info, err)
		}
		if info, err := lstatLocal(filepath.Join(dir, link), ops); err != nil || info.Mode()&fs.ModeSymlink == 0 {
			t.Fatalf("%s lstat followed the link: %v err=%v", link, info, err)
		}
		if info, err := lstatLocal(filepath.Join(dir, link, "a.txt"), ops); err != nil || !info.Mode().IsRegular() {
			t.Fatalf("%s lstat through the link: %v err=%v", link, info, err)
		}
		held, err := openRootLocal(filepath.Join(dir, link), ops)
		if err != nil {
			t.Fatalf("%s root: %v", link, err)
		}
		if _, err := held.Lstat("a.txt"); err != nil {
			t.Fatalf("%s root does not hold a.txt: %v", link, err)
		}
		_ = held.Close()
	}
	if resolved, err := resolveLocal(filepath.Join(dir, "rel", "new", "b.txt"), ops); err != nil || resolved != filepath.Join(dir, "real", "new", "b.txt") {
		t.Fatalf("a missing tail resolved %q err=%v", resolved, err)
	}
	if _, err := openLocal(filepath.Join(dir, "rel", "new"), ops); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("a missing file opened: %v", err)
	}
	for _, try := range []func() error{
		func() error {
			f, err := openLocal(filepath.Join(dir, "share", "secret.txt"), ops)
			if f != nil {
				_ = f.Close()
			}
			return err
		},
		func() error { _, err := resolveLocal(filepath.Join(dir, "share", "secret.txt"), ops); return err },
		func() error { _, err := statLocal(filepath.Join(dir, "share"), ops); return err },
		func() error { _, err := lstatLocal(filepath.Join(dir, "share", "secret.txt"), ops); return err },
		func() error {
			r, err := openRootLocal(filepath.Join(dir, "share"), ops)
			if r != nil {
				_ = r.Close()
			}
			return err
		},
	} {
		if err := try(); !errors.Is(err, ErrNetworkPath) {
			t.Fatalf("a link to the network: err=%v, want ErrNetworkPath", err)
		}
	}
}

func mustMkdir(t *testing.T, path string) {
	t.Helper()
	if err := os.Mkdir(path, 0o700); err != nil {
		t.Fatal(err)
	}
}

func mustSymlink(t *testing.T, target, link string) {
	t.Helper()
	if err := os.Symlink(target, link); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
}
