package tools

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/pathid"
)

// fakeNetwork stands in for the Windows hop walk on a machine where a link
// cannot reach a share: a path whose links lead into net is refused with
// ErrNetworkPath before it is opened, as the walk refuses a hop to a share,
// and every path the boundary hands it is recorded.
type fakeNetwork struct {
	net  string
	mu   sync.Mutex
	seen map[string][]string
}

func installFakeNetwork(t *testing.T, net string) *fakeNetwork {
	t.Helper()
	f := &fakeNetwork{net: net, seen: map[string][]string{}}
	saved := localFS
	t.Cleanup(func() { localFS = saved })
	guard := func(op, path string) error {
		f.mu.Lock()
		f.seen[op] = append(f.seen[op], path)
		f.mu.Unlock()
		if real, err := pathid.Resolve(path); err == nil && pathid.Within(real, net) {
			return &os.PathError{Op: "follow", Path: path, Err: pathid.ErrNetworkPath}
		}
		return nil
	}
	localFS.resolve = func(p string) (string, error) {
		if err := guard("resolve", p); err != nil {
			return "", err
		}
		return saved.resolve(p)
	}
	localFS.open = func(p string) (*os.File, error) {
		if err := guard("open", p); err != nil {
			return nil, err
		}
		return saved.open(p)
	}
	localFS.openRoot = func(p string) (*os.Root, error) {
		if err := guard("openRoot", p); err != nil {
			return nil, err
		}
		return saved.openRoot(p)
	}
	localFS.stat = func(p string) (fs.FileInfo, error) {
		if err := guard("stat", p); err != nil {
			return nil, err
		}
		return saved.stat(p)
	}
	localFS.lstat = func(p string) (fs.FileInfo, error) {
		if err := guard("lstat", filepath.Dir(p)); err != nil {
			return nil, err
		}
		return saved.lstat(p)
	}
	return f
}

func (f *fakeNetwork) count(op, path string) int {
	f.mu.Lock()
	defer f.mu.Unlock()
	n := 0
	for _, p := range f.seen[op] {
		if p == path {
			n++
		}
	}
	return n
}

func (f *fakeNetwork) saw(op, path string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, p := range f.seen[op] {
		if p == path {
			return true
		}
	}
	return false
}

// Every way the boundary reaches a path it has not opened yet goes through
// the hop walk, never the path by name: the check, the open of a file, the
// open of a folder for a walk and the metadata the decision reads. A file or
// folder swapped for a link to a share after the check is refused at the
// open, in plain words, before anything on the share is opened.
func TestProjectReadsReachEveryPathThroughTheHopWalk(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	project, net := filepath.Join(base, "project"), filepath.Join(base, "net")
	for _, dir := range []string{filepath.Join(project, "sub"), filepath.Join(net, "dir")} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	for _, file := range []string{filepath.Join(project, "a.txt"), filepath.Join(net, "secret.txt")} {
		if err := os.WriteFile(file, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(net, filepath.Join(project, "share")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	network := installFakeNetwork(t, net)
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})

	through := filepath.Join(project, "share", "secret.txt")
	if verdict := b.Check(through); verdict.Allowed || !strings.Contains(verdict.Reason, "network location") {
		t.Fatalf("a link to a share was not refused at the check: %+v", verdict)
	}

	// The proof of an open reads the opened file's metadata through the walk
	// too, after the check's own read.
	plain := filepath.Join(project, "b.txt")
	if err := os.WriteFile(plain, []byte("b"), 0o600); err != nil {
		t.Fatal(err)
	}
	opened, verdict, err := b.Open(plain)
	if opened == nil || err != nil {
		t.Fatalf("a plain file inside was not opened: %+v err=%v", verdict, err)
	}
	opened.Close()
	if n := network.count("stat", verdict.Path); n < 2 {
		t.Fatalf("the open's proof read %s's metadata by name (%d reads through the walk)", verdict.Path, n)
	}

	file := filepath.Join(project, "a.txt")
	verdict = b.Check(file)
	if !verdict.Allowed {
		t.Fatalf("a file inside refused: %+v", verdict)
	}
	if !network.saw("stat", verdict.Path) {
		t.Fatalf("the decision read %s's metadata by name, not through the hop walk", verdict.Path)
	}
	swap(t, file, filepath.Join(net, "secret.txt"))
	opened, refused, err := b.OpenVerdict(verdict, file)
	if opened != nil {
		opened.Close()
		t.Fatal("a file swapped for a link to a share was opened")
	}
	if err != nil || refused.Allowed || !strings.Contains(refused.Reason, "network location") || !network.saw("open", verdict.Path) {
		t.Fatalf("the open did not go through the hop walk and refuse the share: verdict=%+v err=%v", refused, err)
	}

	sub := filepath.Join(project, "sub")
	verdict = b.Check(sub)
	if !verdict.Allowed {
		t.Fatalf("a folder inside refused: %+v", verdict)
	}
	swap(t, sub, filepath.Join(net, "dir"))
	dir, refused, err := b.OpenDir(verdict, sub)
	if dir != nil {
		dir.Close()
		t.Fatal("a folder swapped for a link to a share was opened for a walk")
	}
	if err != nil || refused.Allowed || !strings.Contains(refused.Reason, "network location") || !network.saw("openRoot", verdict.Path) {
		t.Fatalf("the folder open did not go through the hop walk and refuse the share: verdict=%+v err=%v", refused, err)
	}
	if errors.Is(err, pathid.ErrNetworkPath) {
		t.Fatal("a refusal came back as an open failure")
	}

	// The metadata a read tool reads around a check goes the same way.
	if _, err := b.Stat(through); !errors.Is(err, pathid.ErrNetworkPath) || !network.saw("stat", through) {
		t.Fatalf("Stat reached a path through a link to a share by name: %v", err)
	}
	if _, err := b.Lstat(through); !errors.Is(err, pathid.ErrNetworkPath) || !network.saw("lstat", filepath.Dir(through)) {
		t.Fatalf("Lstat reached a path through a link to a share by name: %v", err)
	}
}

func swap(t *testing.T, path, target string) {
	t.Helper()
	if err := os.Rename(path, path+"-moved"); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(target, path); err != nil {
		t.Fatal(err)
	}
}
