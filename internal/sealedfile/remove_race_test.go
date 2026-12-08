package sealedfile

import (
	"encoding/hex"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

// fakeSecrets stands in for the OS secret store, so these tests run on every platform.
func fakeSecrets(t *testing.T) {
	t.Helper()
	const prefix = "fake-protected:"
	p, u, i, d := protectKey, unprotectKey, isProtected, deleteKey
	t.Cleanup(func() { protectKey, unprotectKey, isProtected, deleteKey = p, u, i, d })
	protectKey = func(_ string, key []byte) (string, error) { return prefix + hex.EncodeToString(key), nil }
	unprotectKey = func(wire string) ([]byte, bool, error) {
		key, err := hex.DecodeString(strings.TrimPrefix(wire, prefix))
		return key, true, err
	}
	isProtected = func(wire string) bool { return strings.HasPrefix(wire, prefix) }
	deleteKey = func(string) error { return nil }
}

// Dot's (b): a cookie save still writing when sign-out removes the jar must not publish after the removal. Its
// write is held just before it publishes; the removal runs meanwhile; once both are done nothing is on disk.
func TestNoWritePublishesAfterRemove(t *testing.T) {
	fakeSecrets(t)
	root := t.TempDir()
	f, err := Open(root, "cookies")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write([]byte("ZZPSEUDO7731-before")); err != nil {
		t.Fatal(err)
	}
	reached, release := make(chan struct{}), make(chan struct{})
	var once sync.Once
	beforeRename = func(path string) {
		if strings.HasSuffix(path, ".sealed") {
			once.Do(func() { close(reached); <-release })
		}
	}
	t.Cleanup(func() { beforeRename = nil })
	writeErr := make(chan error, 1)
	go func() { writeErr <- f.Write([]byte("ZZPSEUDO7731-late")) }()
	<-reached
	removeErr := make(chan error, 1)
	go func() { removeErr <- f.Remove() }()
	time.Sleep(20 * time.Millisecond) // the removal is under way (or waiting its turn) while the write is held
	close(release)
	if err := <-writeErr; err != nil {
		t.Fatalf("the save admitted before the removal: %v", err)
	}
	if err := <-removeErr; err != nil {
		t.Fatalf("Remove: %v", err)
	}
	for _, name := range []string{"cookies.sealed", "cookies.key"} {
		if _, err := os.Stat(filepath.Join(root, "secure", name)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("%s is on disk after the removal: %v", name, err)
		}
	}
	if err := f.Write([]byte("ZZPSEUDO7731-after")); err == nil {
		t.Fatal("a write after the removal was accepted")
	}
}

// Dot's (b): a removal that fails part way leaves nothing a later Open will read. The next Open finishes the
// removal first, or refuses while it cannot.
func TestFailedRemoveIsFinishedBeforeAnythingIsRead(t *testing.T) {
	fakeSecrets(t)
	root := t.TempDir()
	f, err := Open(root, "cookies")
	if err != nil {
		t.Fatal(err)
	}
	if err := f.Write([]byte("ZZPSEUDO7731-signed-out")); err != nil {
		t.Fatal(err)
	}
	failing := true
	removeFile = func(path string) error {
		if failing && !strings.HasSuffix(path, ".removing") {
			return errors.New("file in use")
		}
		return os.Remove(path)
	}
	t.Cleanup(func() { removeFile = os.Remove })
	if err := f.Remove(); err == nil {
		t.Fatal("Remove reported success while its files stayed")
	}
	if present, err := Present(root, "cookies"); err != nil || !present {
		t.Fatalf("Present = %v, %v", present, err)
	}
	// Still failing: the next Open refuses rather than reading the signed-out data.
	if g, err := Open(root, "cookies"); !errors.Is(err, ErrRemovalPending) {
		var got []byte
		if g != nil {
			got, _ = g.Read()
		}
		t.Fatalf("Open = %v (read %q), want ErrRemovalPending", err, got)
	}
	// Once it can, Open finishes the removal and starts empty, under a new key.
	failing = false
	g, err := Open(root, "cookies")
	if err != nil {
		t.Fatalf("Open after the removal could finish: %v", err)
	}
	if got, err := g.Read(); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Read = %q, %v; want nothing", got, err)
	}
	if _, err := os.Stat(filepath.Join(root, "secure", "cookies.removing")); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("the removal mark stayed: %v", err)
	}
}
