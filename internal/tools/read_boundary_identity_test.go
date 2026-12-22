package tools

import (
	"context"
	"errors"
	"io"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"testing"
)

// linkFolder makes path a link to the folder target: a junction on Windows,
// which needs no privilege.
func linkFolder(t *testing.T, target, path string) {
	t.Helper()
	if runtime.GOOS != "windows" {
		if err := os.Symlink(target, path); err != nil {
			t.Fatal(err)
		}
		return
	}
	if out, err := exec.Command("cmd", "/c", "mklink", "/J", path, target).CombinedOutput(); err != nil {
		t.Fatalf("mklink /J: %v: %s", err, out)
	}
}

// swapFolder puts folder aside and leaves a link to target under its name.
func swapFolder(t *testing.T, folder, target string) {
	t.Helper()
	if err := os.Rename(folder, folder+"-aside"); err != nil {
		t.Fatal(err)
	}
	linkFolder(t, target, folder)
}

func identityFixture(t *testing.T) (project, outside string) {
	t.Helper()
	base, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", filepath.Join(base, "home"))
	t.Setenv("USERPROFILE", filepath.Join(base, "home"))
	project, outside = filepath.Join(base, "project"), filepath.Join(base, "outside")
	writeTestFile(t, filepath.Join(project, "sub", "a.txt"), "checked")
	writeTestFile(t, filepath.Join(project, "deep", "other", "a.txt"), "another")
	writeTestFile(t, filepath.Join(project, "target", "in.txt"), "in")
	writeTestFile(t, filepath.Join(outside, "o.txt"), "OUTSIDE")
	return project, outside
}

func openForTest(t *testing.T, b *ReadBoundary, path string) *DirHandle {
	t.Helper()
	dir, verdict, err := b.OpenDir(b.Check(path), path)
	if dir == nil {
		t.Fatalf("open %s: %+v %v", path, verdict, err)
	}
	t.Cleanup(func() { dir.Close() })
	return dir
}

// The verdict on a link is about the link in the open folder. The folder's
// name leads to another folder of the project by then, which has an entry of
// the same name that leads somewhere else.
func TestCheckChildFollowsTheLinkInTheOpenFolder(t *testing.T) {
	for _, relative := range []bool{false, true} {
		project, outside := identityFixture(t)
		sub, other := filepath.Join(project, "sub"), filepath.Join(project, "deep", "other")
		link := func(folder, name, target string) {
			t.Helper()
			if !relative {
				linkFolder(t, target, filepath.Join(folder, name))
				return
			}
			rel, err := filepath.Rel(folder, target)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.Symlink(rel, filepath.Join(folder, name)); err != nil {
				t.Skipf("relative links unavailable: %v", err)
			}
		}
		link(sub, "out", outside)
		link(other, "out", filepath.Join(project, "target"))
		link(sub, "in", filepath.Join(project, "target"))
		link(other, "in", outside)
		link(sub, "gone", filepath.Join(project, "missing"))
		link(other, "gone", filepath.Join(project, "target"))
		b := NewReadBoundary([]string{project}, nil, CredentialSources{})
		dir := openForTest(t, b, sub)
		swapFolder(t, sub, other)
		for name, allowed := range map[string]bool{"out": false, "in": true, "gone": false, "a.txt": true} {
			_, verdict, err := dir.CheckChild(name, filepath.Join(sub, name))
			if err != nil || verdict.Allowed != allowed {
				t.Errorf("relative=%t %s: %+v %v, want allowed=%t", relative, name, verdict, err, allowed)
			}
			if want := filepath.Join(project, "target"); name == "in" && verdict.Path != want {
				t.Errorf("relative=%t in: the verdict is about %s, want %s", relative, verdict.Path, want)
			}
		}
	}
}

// What is opened on a verdict is what the verdict was given for. Another
// folder of the project under the same name is allowed too, and is not it.
func TestOpenRefusesAnotherAllowedFolderThanTheOneChecked(t *testing.T) {
	project, _ := identityFixture(t)
	sub, other := filepath.Join(project, "sub"), filepath.Join(project, "deep", "other")
	writeTestFile(t, filepath.Join(other, "new.txt"), "new")
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})
	file, missing, folder := b.Check(filepath.Join(sub, "a.txt")), b.Check(filepath.Join(sub, "new.txt")), b.Check(sub)
	swapFolder(t, sub, other)
	if opened, verdict, err := b.OpenVerdict(file, filepath.Join(sub, "a.txt")); opened != nil || err != nil || verdict.Allowed {
		if opened != nil {
			body, _ := io.ReadAll(opened)
			opened.Close()
			t.Errorf("read %q", body)
		}
		t.Errorf("file: %+v %v", verdict, err)
	}
	if opened, verdict, err := b.OpenVerdict(missing, filepath.Join(sub, "new.txt")); opened != nil || !errors.Is(err, fs.ErrNotExist) {
		if opened != nil {
			opened.Close()
		}
		t.Errorf("a file that was missing when it was checked: opened=%t %+v %v", opened != nil, verdict, err)
	}
	if opened, verdict, err := b.OpenDir(folder, sub); opened != nil || err != nil || verdict.Allowed {
		if opened != nil {
			opened.Close()
		}
		t.Errorf("folder: opened=%t %+v %v", opened != nil, verdict, err)
	}
}

// An entry of an open folder replaced by a link to another entry of it is not
// the entry that was checked.
func TestOpenFileRefusesAnotherEntryThanTheOneChecked(t *testing.T) {
	project, _ := identityFixture(t)
	sub := filepath.Join(project, "sub")
	writeTestFile(t, filepath.Join(sub, "b.txt"), "b")
	writeTestFile(t, filepath.Join(sub, "d", "x"), "x")
	writeTestFile(t, filepath.Join(sub, "e", "x"), "x")
	b := NewReadBoundary([]string{project}, nil, CredentialSources{})
	dir := openForTest(t, b, sub)
	_, file, err := dir.CheckChild("a.txt", filepath.Join(sub, "a.txt"))
	if err != nil {
		t.Fatal(err)
	}
	_, folder, err := dir.CheckChild("d", filepath.Join(sub, "d"))
	if err != nil {
		t.Fatal(err)
	}
	for _, pair := range [][2]string{{"a.txt", "b.txt"}, {"d", "e"}} {
		if err := errors.Join(os.Rename(filepath.Join(sub, pair[0]), filepath.Join(sub, pair[0]+"-aside")),
			os.Rename(filepath.Join(sub, pair[1]), filepath.Join(sub, pair[0]))); err != nil {
			t.Fatal(err)
		}
	}
	if opened, verdict, err := dir.OpenFile("a.txt", filepath.Join(sub, "a.txt"), file); opened != nil || err != nil || verdict.Allowed {
		if opened != nil {
			opened.Close()
		}
		t.Errorf("file: opened=%t %+v %v", opened != nil, verdict, err)
	}
	if opened, verdict, err := dir.OpenSubdir("d", filepath.Join(sub, "d"), folder); opened != nil || err != nil || verdict.Allowed {
		if opened != nil {
			opened.Close()
		}
		t.Errorf("folder: opened=%t %+v %v", opened != nil, verdict, err)
	}
}

// A repository folder replaced by another one at the same path, while Git was
// reading by that path, withholds what was read.
func TestConfirmProjectRepositoryTellsAReplacedFolder(t *testing.T) {
	project, _ := identityFixture(t)
	repository := func(root string) {
		writeTestFile(t, filepath.Join(root, ".git", "HEAD"), "ref: refs/heads/main")
		writeTestFile(t, filepath.Join(root, ".git", "objects", "info", "packs"), "")
	}
	repository(project)
	repository(filepath.Join(project, "deep", "other"))
	ctx := WithReadBoundary(context.Background(), NewReadBoundary([]string{project}, nil, CredentialSources{}))
	ctx, err := WithProjectRepository(ctx, "test", "test", project)
	if err != nil {
		t.Fatal(err)
	}
	if err := ConfirmProjectRepository(ctx, "test", "test"); err != nil {
		t.Fatalf("an unchanged repository: %v", err)
	}
	if err := errors.Join(os.Rename(filepath.Join(project, ".git"), filepath.Join(project, "git-aside")),
		os.Rename(filepath.Join(project, "deep", "other", ".git"), filepath.Join(project, ".git"))); err != nil {
		t.Fatal(err)
	}
	if err := ConfirmProjectRepository(ctx, "test", "test"); err == nil {
		t.Fatal("another repository at the same path was taken for the one checked")
	}
}
