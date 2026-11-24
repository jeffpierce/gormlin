package downloadfolder

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

func TestFolderAndNames(t *testing.T) {
	dir := t.TempDir()
	got, err := Folder(dir)
	if err != nil || got != dir {
		t.Fatalf("Folder(%q) = %q, %v", dir, got, err)
	}
	var f *Failure
	if _, err := Folder(filepath.Join(dir, "missing")); !errors.As(err, &f) || f.Code != CodeMissing {
		t.Fatalf("missing folder: %v", err)
	}
	if _, err := Folder("relative/dir"); !errors.As(err, &f) || f.Code != CodeNotAbsolute {
		t.Fatalf("relative folder: %v", err)
	}
	if err := os.WriteFile(filepath.Join(dir, "a.txt"), nil, 0o644); err != nil {
		t.Fatal(err)
	}
	var names Names
	p1, _ := names.Pick(dir, "a.txt", 1)
	p2, _ := names.Pick(dir, "a.txt", 2)
	if filepath.Base(p1) != "a (1).txt" || filepath.Base(p2) != "a (2).txt" {
		t.Fatalf("picked %q, %q", p1, p2)
	}
	names.Release(1)
	if p, _ := names.Pick(dir, "a.txt", 3); filepath.Base(p) != "a (1).txt" {
		t.Fatalf("after release picked %q", p)
	}
	if p, _ := names.Pick(dir, "../..", 4); filepath.Dir(p) != dir {
		t.Fatalf("unsafe name picked %q", p)
	}
	if p, _ := names.Pick(dir, " . ", 5); filepath.Base(p) != "download" {
		t.Fatalf("empty name picked %q", p)
	}
	if d, err := Default(); err != nil || !filepath.IsAbs(d) {
		t.Fatalf("Default() = %q, %v", d, err)
	}
}
