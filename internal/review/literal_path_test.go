package review

import (
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// The root is resolved once, when a change is captured. A captured root that
// later became a link to another folder is refused, not resolved again.
func TestLiteralPathRefusesRootReplacedByLink(t *testing.T) {
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	root, outside := filepath.Join(base, "repo"), filepath.Join(base, "outside")
	for _, dir := range []string{root, outside} {
		if err := os.Mkdir(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := literalPath(root, "file.txt"); err != nil {
		t.Fatalf("captured root: %v", err)
	}
	if err := os.Remove(root); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(outside, root); err != nil {
		if runtime.GOOS == "windows" {
			t.Skipf("symlinks unavailable: %v", err)
		}
		t.Fatal(err)
	}
	if _, err := literalPath(root, "file.txt"); err == nil || !strings.Contains(err.Error(), "escapes repository") {
		t.Fatalf("root replaced by a link: %v", err)
	}
}
