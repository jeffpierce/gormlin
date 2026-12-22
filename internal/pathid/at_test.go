package pathid

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"testing"
)

// The At functions follow a link of the folder that is open. The folder was
// moved, and its old name leads to another one with a link of the same name.
func TestAtFollowsTheLinkOfTheOpenFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	for path, body := range map[string]string{
		at("a", "sub", "file.txt"): "plain", at("a", "beside.txt"): "beside a", at("a", "way", "in.txt"): "through a",
		at("b", "beside.txt"): "beside b", at("c", "sub", "file.txt"): "other", at("c", "beside.txt"): "beside c",
	} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(body), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	for link, target := range map[string]string{
		at("a", "sub", "up.txt"):    filepath.Join("..", "beside.txt"),
		at("a", "sub", "far.txt"):   at("b", "beside.txt"),
		at("a", "sub", "twice.txt"): "up.txt",
		at("a", "sub", "deep.txt"):  filepath.Join("..", "way", "in.txt"),
		at("a", "sub", "gone.txt"):  filepath.Join("..", "missing.txt"),
		at("a", "sub", "loop.txt"):  "loop.txt",
		at("c", "sub", "up.txt"):    filepath.Join("..", "..", "b", "beside.txt"),
	} {
		mustSymlink(t, target, link)
	}
	dir, err := openRootLocal(at("a", "sub"), rootHops(func(string) bool { return false })) // lets the folder be renamed on Windows
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := errors.Join(os.Rename(at("a", "sub"), at("a", "moved")), os.Rename(at("c", "sub"), at("a", "sub"))); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]string{
		"up.txt": {at("a", "beside.txt"), "beside a"}, "far.txt": {at("b", "beside.txt"), "beside b"},
		"twice.txt": {at("a", "beside.txt"), "beside a"}, "deep.txt": {at("a", "way", "in.txt"), "through a"},
		"file.txt": {at("a", "moved", "file.txt"), "plain"},
	} {
		path, info, err := StatAt(dir, name)
		if err != nil || path != want[0] || info.Size() != int64(len(want[1])) {
			t.Errorf("%s leads to %q %v %v, want %s", name, path, info, err, want[0])
		}
		file, err := OpenAt(dir, name)
		if err != nil {
			t.Errorf("open %s: %v", name, err)
			continue
		}
		body := make([]byte, 64)
		n, _ := file.Read(body)
		_ = file.Close()
		if string(body[:n]) != want[1] {
			t.Errorf("%s holds %q, want %q", name, body[:n], want[1])
		}
	}
	if _, _, err := StatAt(dir, "gone.txt"); !errors.Is(err, fs.ErrNotExist) || !os.IsNotExist(err) {
		t.Errorf("a dangling link: %v", err)
	}
	for _, name := range []string{"loop.txt", "..", "../beside.txt", "", "a/b"} {
		if path, _, err := StatAt(dir, name); err == nil {
			t.Errorf("%q leads to %s", name, path)
		}
	}
}

// The walk that the At functions make on Windows, on every system: a relative
// target goes on from the folder that holds the link, and a link to the
// network is refused.
func TestWalkFromStaysWithTheOpenFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	for _, folder := range []string{"a/sub", "a/target", "net", "c/sub"} {
		if err := os.MkdirAll(filepath.Join(base, filepath.FromSlash(folder)), 0o700); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink(t, filepath.Join("..", "target"), filepath.Join(base, "a", "sub", "in"))
	mustSymlink(t, filepath.Join(base, "net"), filepath.Join(base, "a", "sub", "share"))
	mustSymlink(t, filepath.Join("..", ".."), filepath.Join(base, "c", "sub", "in"))
	ops := rootHops(func(p string) bool { return Within(p, filepath.Join(base, "net")) })
	dir, err := openRootLocal(filepath.Join(base, "a", "sub"), ops)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := errors.Join(os.Rename(filepath.Join(base, "a", "sub"), filepath.Join(base, "a", "moved")),
		os.Rename(filepath.Join(base, "c", "sub"), filepath.Join(base, "a", "sub"))); err != nil {
		t.Fatal(err)
	}
	end, err := walkFrom(dir, "in", ops)
	if err != nil {
		t.Fatal(err)
	}
	path, err := end.final()
	_ = end.dir.Close()
	if err != nil || path != filepath.Join(base, "a", "target") {
		t.Errorf("in leads to %s %v", path, err)
	}
	if _, err := walkFrom(dir, "share", ops); !errors.Is(err, ErrNetworkPath) {
		t.Errorf("a link to the network: %v", err)
	}
}
