package tools

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

func writeTestFile(t *testing.T, path, body string) {
	t.Helper()
	if err := errors.Join(os.MkdirAll(filepath.Dir(path), 0o755), os.WriteFile(path, []byte(body), 0o600)); err != nil {
		t.Fatal(err)
	}
}

func requireFile(t *testing.T, path, want string) {
	t.Helper()
	got, err := os.ReadFile(path)
	if want == "" && errors.Is(err, fs.ErrNotExist) {
		return
	}
	if err != nil || string(got) != want {
		t.Fatalf("%s holds %q (%v), want %q", path, got, err, want)
	}
}

// moveThrough moves source as fs move does: both folders opened, then the entry.
func moveThrough(b *ReadBoundary, source, destination string, overwrite bool) (ReadVerdict, error) {
	from, verdict, err := b.OpenWriteFolder(source)
	if from == nil {
		return verdict, err
	}
	defer from.Dir.Close()
	to, verdict, err := b.OpenWriteFolder(destination)
	if to == nil {
		return verdict, err
	}
	defer to.Dir.Close()
	return from.Dir.Rename(from.Name, source, to.Dir, to.Name, overwrite, nil)
}

func appendThrough(b *ReadBoundary, path string) (*os.File, bool, ReadVerdict, error) {
	folder, verdict, err := b.OpenWriteFolder(path)
	if folder == nil {
		return nil, false, verdict, err
	}
	defer folder.Dir.Close()
	return folder.Dir.OpenAppend(folder.Name, path)
}

// afterOpening runs swap once, right after the boundary has confirmed the
// open file at path: the moment between a check and the effect it allows.
func afterOpening(t *testing.T, path string, swap func()) {
	t.Helper()
	path, err := filepath.EvalSymlinks(path)
	if err != nil {
		t.Fatal(err)
	}
	real := finalPathOf
	t.Cleanup(func() { finalPathOf = real })
	finalPathOf = func(file *os.File) (string, error) {
		final, err := real(file)
		if err == nil && final == path && swap != nil {
			run := swap
			swap = nil
			run()
		}
		return final, err
	}
}

// Another file takes the source's name between the check and the rename. It
// never reaches the destination, which keeps what it had when nothing moved.
func TestProjectMoveMovesOnlyTheFileThatWasChecked(t *testing.T) {
	for name, overwrite := range map[string]bool{"new name": false, "overwrite": true} {
		t.Run(name, func(t *testing.T) {
			base := t.TempDir()
			source, destination := filepath.Join(base, "sub", "a.txt"), filepath.Join(base, "b.txt")
			writeTestFile(t, source, "checked")
			old := ""
			if overwrite {
				old = "old"
				writeTestFile(t, destination, old)
			}
			afterOpening(t, source, func() {
				if err := os.Rename(source, source+".aside"); err != nil {
					t.Fatal(err)
				}
				writeTestFile(t, source, "SWAPPED IN")
			})
			verdict, err := moveThrough(NewReadBoundary([]string{base}, nil, CredentialSources{}), source, destination, overwrite)
			if err != nil {
				t.Fatal(err)
			}
			requireFile(t, source, "SWAPPED IN")
			if runtime.GOOS == "windows" { // the open file itself moves
				if !verdict.Allowed {
					t.Fatalf("the checked file was not moved: %+v", verdict)
				}
				requireFile(t, destination, "checked")
				return
			}
			if verdict.Allowed || !strings.Contains(verdict.Cause, "not the file checked") || !strings.Contains(verdict.Reason, "it was put back") {
				t.Fatalf("a file swapped in was moved: %+v", verdict)
			}
			requireFile(t, destination, old)
			if left, _ := filepath.Glob(filepath.Join(base, "*", ".gormlin-move-*")); len(left) != 0 {
				t.Fatalf("private names left: %v", left)
			}
		})
	}
}

// What a plain rename did, a move through handles still does.
func TestProjectMoveKeepsOrdinaryMoves(t *testing.T) {
	base := t.TempDir()
	boundary := NewReadBoundary([]string{base}, nil, CredentialSources{})
	at := func(parts ...string) string { return filepath.Join(append([]string{base}, parts...)...) }
	move := func(from, to string, overwrite bool) error {
		t.Helper()
		verdict, err := moveThrough(boundary, from, to, overwrite)
		if err == nil && !verdict.Allowed {
			t.Fatalf("move of %s was refused: %+v", from, verdict)
		}
		return err
	}
	writeTestFile(t, at("a.txt"), "a")
	writeTestFile(t, at("dir", "inner.txt"), "inner")
	writeTestFile(t, at("taken.txt"), "taken")
	if err := move(at("a.txt"), at("dir", "b.txt"), false); err != nil {
		t.Fatal(err)
	}
	requireFile(t, at("dir", "b.txt"), "a")
	requireFile(t, at("a.txt"), "")
	if err := move(at("dir", "b.txt"), at("taken.txt"), false); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("move onto a file: %v", err)
	}
	requireFile(t, at("taken.txt"), "taken")
	reader, err := os.OpenInRoot(base, "taken.txt") // someone is reading it, and lets it be replaced
	if err != nil {
		t.Fatal(err)
	}
	if err := move(at("dir", "b.txt"), at("taken.txt"), true); err != nil {
		t.Fatalf("overwrite: %v", err)
	}
	reader.Close()
	requireFile(t, at("taken.txt"), "a")
	for _, step := range [][2]string{{"taken.txt", "x"}, {"x", "taken.txt"}} { // the shortest name there is
		if err := move(at(step[0]), at(step[1]), true); err != nil {
			t.Fatalf("%v: %v", step, err)
		}
	}
	if err := move(at("dir"), at("moved dir"), false); err != nil {
		t.Fatalf("folder: %v", err)
	}
	requireFile(t, at("moved dir", "inner.txt"), "inner")
	if err := move(at("taken.txt"), at("moved dir"), true); !errors.Is(err, fs.ErrExist) {
		t.Fatalf("overwrite of a folder: %v", err)
	}
	if err := move(at("missing"), at("x"), false); !errors.Is(err, fs.ErrNotExist) {
		t.Fatalf("missing source: %v", err)
	}
	if err := os.Symlink("taken.txt", at("link")); err != nil {
		if runtime.GOOS != "windows" {
			t.Fatal(err)
		}
		t.Logf("symlink not covered here: %v", err)
		return
	}
	if err := move(at("link"), at("link2"), false); err != nil {
		t.Fatalf("link: %v", err)
	}
	if target, err := os.Readlink(at("link2")); err != nil || target != "taken.txt" {
		t.Fatalf("the link did not move as itself: %q %v", target, err)
	}
}

// A write stays in the project: added folders are for reading, and .git is.
func TestProjectWriteFoldersAreProjectFoldersOutsideGitMetadata(t *testing.T) {
	base := t.TempDir()
	project := filepath.Join(base, "project")
	writeTestFile(t, filepath.Join(project, "a.txt"), "a")
	writeTestFile(t, filepath.Join(project, ".git", "config"), "config")
	writeTestFile(t, filepath.Join(base, "added", "x.txt"), "added")
	boundary := NewReadBoundary([]string{project}, nil, CredentialSources{})
	added, _ := openBoundaryFolder(filepath.Join(base, "added"), ReadPathAddedFolder, "rule")
	boundary.folders = append(boundary.folders, added)
	for _, path := range []string{filepath.Join(project, ".git", "config"), filepath.Join(base, "added", "x.txt"), filepath.Join(base, "x.txt")} {
		if file, _, verdict, err := appendThrough(boundary, path); file != nil || err != nil || verdict.Allowed {
			t.Fatalf("append to %s: %v %+v %v", path, file != nil, verdict, err)
		}
		if verdict, err := moveThrough(boundary, filepath.Join(project, "a.txt"), path, true); err != nil || verdict.Allowed {
			t.Fatalf("move to %s: %+v %v", path, verdict, err)
		}
	}
	requireFile(t, filepath.Join(project, "a.txt"), "a")
	for _, created := range []bool{true, false} {
		file, new, _, err := appendThrough(boundary, filepath.Join(project, "log.txt"))
		if err != nil || file == nil || new != created {
			t.Fatalf("append: created=%t %v", new, err)
		}
		_, err = file.WriteString("line\n")
		if err := errors.Join(err, file.Close()); err != nil {
			t.Fatal(err)
		}
	}
	requireFile(t, filepath.Join(project, "log.txt"), "line\nline\n")
}

// The write was allowed on a path; its folder can be another one of the
// project by the time it is opened. The entry is checked in the folder that
// was opened: a credential location or .git there is not written.
func TestProjectWriteChecksTheEntryInTheOpenedFolder(t *testing.T) {
	home, err := filepath.EvalSymlinks(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	writeTestFile(t, filepath.Join(home, ".git", "config"), "config")
	writeTestFile(t, filepath.Join(home, ".ssh", "id"), "key")
	writeTestFile(t, filepath.Join(home, "sub", "x"), "x")
	boundary := NewReadBoundary([]string{home}, nil, CredentialSources{})
	for _, path := range []string{".ssh", ".netrc", ".git", filepath.Join(".ssh", "new", "id"), filepath.Join(".git", "new", "x")} {
		if folder, verdict, err := boundary.OpenWriteFolder(filepath.Join(home, path)); folder != nil || err != nil || verdict.Allowed {
			t.Errorf("%s: opened=%t %+v %v", path, folder != nil, verdict, err)
		}
	}
	for _, made := range []string{filepath.Join(".ssh", "new"), filepath.Join(".git", "new")} {
		if _, err := os.Lstat(filepath.Join(home, made)); !errors.Is(err, fs.ErrNotExist) {
			t.Errorf("%s was made: %v", made, err)
		}
	}
	folder, verdict, err := boundary.OpenWriteFolder(filepath.Join(home, "sub", "a", "b", "f"))
	if err != nil || folder == nil || strings.Join(folder.Missing, "/") != "a/b" {
		t.Fatalf("missing folders: %+v %+v %v", folder, verdict, err)
	}
	if folder, verdict, err = folder.Make(); err != nil || folder == nil || folder.Name != "f" || len(folder.Missing) != 0 {
		t.Fatalf("new folders: %+v %+v %v", folder, verdict, err)
	}
	folder.Dir.Close()
	if info, err := os.Stat(filepath.Join(home, "sub", "a", "b")); err != nil || !info.IsDir() {
		t.Fatalf("the folders were not made: %v", err)
	}
}
