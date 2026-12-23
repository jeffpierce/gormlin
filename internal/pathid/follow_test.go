package pathid

import (
	"errors"
	"net"
	"os"
	"path/filepath"
	"testing"
)

// The folder was moved, and its old name leads to another one with entries of
// the same names: the open one is listed, and its links are followed.
func TestFollowAndListTheOpenFolder(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	at := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	for path, body := range map[string]string{at("a", "sub", "file.txt"): "plain", at("b", "x.txt"): "through a", at("c", "sub", "file.txt"): "other", at("c", "sub", "more.txt"): ""} {
		if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o700), os.WriteFile(path, []byte(body), 0o600)); err != nil {
			t.Fatal(err)
		}
	}
	mustSymlink(t, filepath.Join("..", "b", "x.txt"), at("a", "sub", "up.txt")) // from where the folder is by then
	mustSymlink(t, at("b", "x.txt"), at("a", "sub", "far.txt"))
	mustSymlink(t, "missing", at("a", "sub", "gone.txt"))
	mustSymlink(t, at("a", "sub", "file.txt"), at("c", "sub", "far.txt"))
	dir, err := OpenRootLocal(at("a", "sub"))
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	if err := errors.Join(os.Rename(at("a", "sub"), at("moved")), os.Rename(at("c", "sub"), at("a", "sub"))); err != nil {
		t.Fatal(err)
	}
	for name, want := range map[string][2]string{"file.txt": {at("moved", "file.txt"), "plain"}, "up.txt": {at("b", "x.txt"), "through a"}, "far.txt": {at("b", "x.txt"), "through a"}} {
		for _, read := range []bool{false, true} {
			file, err := FollowAt(dir, name, read)
			if err != nil {
				t.Errorf("%s: %v", name, err)
				continue
			}
			path, pathErr := FinalPath(file)
			info, infoErr := file.Stat()
			if pathErr != nil || infoErr != nil || path != want[0] || info.Size() != int64(len(want[1])) {
				t.Errorf("%s read=%t leads to %q %v %v, want %s", name, read, path, pathErr, infoErr, want[0])
			}
			body := make([]byte, 64)
			if n, _ := file.Read(body); read && string(body[:n]) != want[1] {
				t.Errorf("%s holds %q", name, body[:n])
			}
			_ = file.Close()
		}
	}
	if _, err := FollowAt(dir, "gone.txt", false); !os.IsNotExist(err) {
		t.Errorf("a dangling link: %v", err)
	}
	for _, name := range []string{"..", "../b", "", "a/b"} {
		if file, err := FollowAt(dir, name, false); err == nil {
			t.Errorf("%q was followed to %s", name, file.Name())
		}
	}
	entries, identified, err := ListAt(dir)
	if err != nil || len(entries) != 4 {
		t.Fatalf("listed %v: %v", entries, err)
	}
	for _, entry := range entries {
		here, err := dir.Lstat(entry.Name())
		if err != nil || here.Mode().Type() != entry.Type() {
			t.Errorf("%s is %v, listed as %v: %v", entry.Name(), here, entry.Type(), err)
		}
		if info, err := entry.Info(); identified && (err != nil || !os.SameFile(info, here)) {
			t.Errorf("the listing took %s for another file: %v", entry.Name(), err)
		}
	}
}

// A socket cannot be opened and is no link: it can be looked at where it is.
func TestFollowLooksAtASocket(t *testing.T) {
	base, err := os.MkdirTemp("", "s") // a socket's path has to be short
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = os.RemoveAll(base) })
	listener, err := net.Listen("unix", filepath.Join(base, "s"))
	if err != nil {
		t.Skipf("no sockets here: %v", err)
	}
	defer listener.Close()
	dir, err := os.OpenRoot(base)
	if err != nil {
		t.Fatal(err)
	}
	defer dir.Close()
	want, err := dir.Lstat("s")
	if err != nil {
		t.Fatal(err)
	}
	file, err := FollowAt(dir, "s", false)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if info, err := file.Stat(); err != nil || !os.SameFile(info, want) {
		t.Errorf("another file: %v", err)
	}
}
