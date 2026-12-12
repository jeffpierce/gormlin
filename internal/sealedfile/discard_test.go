package sealedfile

import (
	"errors"
	"os"
	"path/filepath"
	"testing"
)

// Dot's pass 2 (c): a sign-out must save its intent to discard without opening the sealed file first. With the OS
// secret store unreachable, the old order (open the file, then remove it) failed before anything reached disk, and
// the next start restored what the sign-out meant to delete. Discard marks the file first; the next start finishes
// the removal, secret-store item included, and reads nothing.
func TestDiscardWithTheSecretStoreDownSurvivesARestart(t *testing.T) {
	fakeSecrets(t)
	root := t.TempDir()
	f, err := Open(root, "cookies")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write([]byte("ZZPSEUDO4410-cookie")); err != nil {
		t.Fatal(err)
	}
	working, workingDelete := unprotectKey, deleteKey
	var deleted []string
	unprotectKey = func(string) ([]byte, bool, error) { return nil, false, errors.New("secret store locked") }
	deleteKey = func(string) error { return errors.New("secret store locked") }

	if err := Discard(root, "cookies"); err == nil {
		t.Fatal("Discard reported success with the secret store down")
	}
	if !MarkedForRemoval(root, "cookies") {
		t.Fatal("the intent to discard is not on disk")
	}

	// Restart, with the secret store back.
	unprotectKey = working
	deleteKey = func(wire string) error { deleted = append(deleted, wire); return workingDelete(wire) }
	again, err := Open(root, "cookies")
	if err != nil {
		t.Fatalf("Open after the restart: %v", err)
	}
	if plain, err := again.Read(); err == nil {
		t.Fatalf("the discarded file was read back after a restart: %q", plain)
	}
	if MarkedForRemoval(root, "cookies") {
		t.Fatal("the mark stayed after the removal finished")
	}
	if len(deleted) == 0 {
		t.Fatal("the secret-store item of the discarded key was never deleted")
	}
}

// Discard while the secret store refuses keeps refusing to read until the removal finishes.
func TestDiscardedFileIsNotOpenedWhileTheRemovalCannotFinish(t *testing.T) {
	fakeSecrets(t)
	root := t.TempDir()
	f, err := Open(root, "sso-refresh")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write([]byte("ZZPSEUDO4410-refresh")); err != nil {
		t.Fatal(err)
	}
	failRemove := removeFile
	removeFile = func(path string) error {
		if filepath.Ext(path) == ".sealed" {
			return errors.New("file in use")
		}
		return failRemove(path)
	}
	t.Cleanup(func() { removeFile = failRemove })
	if err := Discard(root, "sso-refresh"); err == nil {
		t.Fatal("Discard reported success with the data file still on disk")
	}
	if _, err := Open(root, "sso-refresh"); !errors.Is(err, ErrRemovalPending) {
		t.Fatalf("Open while the removal cannot finish: %v, want ErrRemovalPending", err)
	}
}

// With nothing on disk, Discard writes nothing.
func TestDiscardOfNothingWritesNothing(t *testing.T) {
	fakeSecrets(t)
	root := t.TempDir()
	if err := Discard(root, "cookies"); err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(root, "secure")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Discard of nothing created %v", err)
	}
}
