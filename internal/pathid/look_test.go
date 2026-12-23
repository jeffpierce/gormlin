package pathid

import (
	"os"
	"path/filepath"
	"testing"
)

func TestLookNamesAndIdentifiesWhatAPathLeadsTo(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	file := filepath.Join(base, "f.txt")
	if err := os.WriteFile(file, []byte("x"), 0o200); err != nil { // not readable
		t.Fatal(err)
	}
	paths := map[string]string{file: file, base: base}
	if link := filepath.Join(base, "link"); os.Symlink(file, link) == nil {
		paths[link] = file
	}
	for path, want := range paths {
		real, info, err := Look(path)
		if err != nil {
			t.Fatal(err)
		}
		now, err := os.Stat(path)
		if err != nil || real != want || !os.SameFile(now, info) {
			t.Errorf("%s: %s %v %v", path, real, info, err)
		}
	}
	if _, _, err := Look(filepath.Join(base, "none")); !os.IsNotExist(err) {
		t.Errorf("a missing file: %v", err)
	}
}
