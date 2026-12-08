package pathid

import (
	"errors"
	"io/fs"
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

// fakeTree is a file system of entries and link targets; every lstat is
// recorded, so a test can prove where the walk looked and where it did not.
type fakeTree struct {
	modes   map[string]fs.FileMode
	links   map[string]string
	visited []string
}

func (t *fakeTree) ops() linkOps {
	return linkOps{
		lstat: func(p string) (fs.FileInfo, error) {
			t.visited = append(t.visited, p)
			mode, ok := t.modes[p]
			if !ok {
				return nil, fs.ErrNotExist
			}
			return fakeInfo{name: filepath.Base(p), mode: mode}, nil
		},
		readlink: func(p string) (string, error) {
			if target, ok := t.links[p]; ok {
				return target, nil
			}
			return "", errors.New("not a link")
		},
		isNetwork: func(p string) bool { return strings.HasPrefix(p, "/net/") },
	}
}

func root(parts ...string) string {
	return string(filepath.Separator) + filepath.Join(parts...)
}

// A link whose target is a network location stops the walk before anything
// past the link is looked at, let alone opened.
func TestWalkLinksRefusesAHopToTheNetworkWithoutContactingIt(t *testing.T) {
	tree := &fakeTree{
		modes: map[string]fs.FileMode{root("p"): fs.ModeDir, root("p", "share"): fs.ModeSymlink},
		links: map[string]string{root("p", "share"): "/net/host/share"},
	}
	_, err := walkLinks(root("p", "share", "secret.txt"), tree.ops())
	if !errors.Is(err, ErrNetworkPath) {
		t.Fatalf("err=%v, want ErrNetworkPath", err)
	}
	for _, seen := range tree.visited {
		if strings.HasPrefix(seen, "/net/") {
			t.Fatalf("the walk looked at %s on the network", seen)
		}
	}
}

// Local links are followed one hop at a time, relative targets included; a
// junction-like irregular entry is followed too; an irregular entry that is
// not a link (a cloud placeholder) is data in place.
func TestWalkLinksFollowsLocalLinksAndLeavesPlaceholders(t *testing.T) {
	tree := &fakeTree{
		modes: map[string]fs.FileMode{
			root("p"): fs.ModeDir, root("p", "rel"): fs.ModeSymlink, root("p", "real"): fs.ModeDir,
			root("p", "real", "junction"): fs.ModeIrregular, root("q"): fs.ModeDir, root("q", "cloud.txt"): fs.ModeIrregular,
		},
		links: map[string]string{root("p", "rel"): "real", root("p", "real", "junction"): root("q")},
	}
	got, err := walkLinks(root("p", "rel", "junction", "cloud.txt"), tree.ops())
	if err != nil || got != root("q", "cloud.txt") {
		t.Fatalf("got %q err=%v", got, err)
	}
	if _, err := walkLinks(root("p", "rel", "junction", "missing", "x"), tree.ops()); err != nil {
		t.Fatalf("a missing tail: %v", err)
	}
}

// A symlink that cannot be read is an error, never taken by its name; a loop
// ends.
func TestWalkLinksRefusesUnreadableLinksAndLoops(t *testing.T) {
	tree := &fakeTree{modes: map[string]fs.FileMode{root("p"): fs.ModeDir, root("p", "bad"): fs.ModeSymlink, root("p", "loop"): fs.ModeSymlink},
		links: map[string]string{root("p", "loop"): root("p", "loop")}}
	if _, err := walkLinks(root("p", "bad", "x"), tree.ops()); err == nil {
		t.Fatal("an unreadable link was taken by its name")
	}
	if _, err := walkLinks(root("p", "loop"), tree.ops()); err == nil {
		t.Fatal("a link loop did not end")
	}
}
