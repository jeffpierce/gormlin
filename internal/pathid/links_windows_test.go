//go:build windows

package pathid

import (
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
)

// Every name of an open file is listed, in every folder, also when the list
// outgrows the first buffer; a file with one name lists none.
func TestLinkPathsNamesEveryHardLink(t *testing.T) {
	base, err := Resolve(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	other := filepath.Join(base, "other")
	if err := os.Mkdir(other, 0o755); err != nil {
		t.Fatal(err)
	}
	first := filepath.Join(base, "first")
	if err := os.WriteFile(first, []byte("x"), 0o600); err != nil {
		t.Fatal(err)
	}
	file, err := os.Open(first)
	if err != nil {
		t.Fatal(err)
	}
	defer file.Close()
	if paths, err := LinkPaths(file); err != nil || paths != nil {
		t.Fatalf("one name: %v %v", paths, err)
	}
	want := []string{first}
	for i := range 150 {
		name := filepath.Join(other, fmt.Sprintf("%03d%s", i, strings.Repeat("n", 80)))
		if err := os.Link(first, name); err != nil {
			t.Fatal(err)
		}
		want = append(want, name)
	}
	paths, err := LinkPaths(file)
	slices.Sort(paths)
	slices.Sort(want)
	if err != nil || !slices.Equal(paths, want) {
		t.Fatalf("listed %d of %d names: %v", len(paths), len(want), err)
	}
}
