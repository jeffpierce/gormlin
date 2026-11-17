package filewatch

import (
	"os"
	"path/filepath"
	"runtime"
	"testing"
	"time"
)

// settle lets the notifications of the last step arrive, then drops them.
func settle(w Watcher) {
	time.Sleep(150 * time.Millisecond)
	for {
		select {
		case <-w.Changes():
		default:
			return
		}
	}
}

func expectChange(t *testing.T, w Watcher, what string) {
	t.Helper()
	select {
	case <-w.Changes():
	case <-time.After(2 * time.Second):
		t.Fatalf("%s was not reported", what)
	}
}

// A write in place and a save by rename of the watched file are each
// reported; a write to another file in the same folder is not. Nothing is
// reported while nothing changes.
func TestWatchReportsTheWatchedFileOnly(t *testing.T) {
	dir := t.TempDir()
	watched, other := filepath.Join(dir, "gormlin.json"), filepath.Join(dir, "notes.txt")
	for _, path := range []string{watched, other} {
		if err := os.WriteFile(path, []byte("{}"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	w, err := Watch(watched)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = w.Close() })

	select {
	case <-w.Changes():
		t.Fatal("a change was reported while nothing changed")
	case <-time.After(300 * time.Millisecond):
	}

	if err := os.WriteFile(watched, []byte(`{"general":{}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	expectChange(t, w, "a write of the watched file")
	settle(w)

	replacement := filepath.Join(dir, "gormlin.json.tmp")
	if err := os.WriteFile(replacement, []byte(`{"general":{"a":1}}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(replacement, watched); err != nil {
		t.Fatal(err)
	}
	expectChange(t, w, "a save by rename of the watched file")
	settle(w)

	if runtime.GOOS == "darwin" {
		t.Log("macOS names no entry; the caller compares the files")
	} else {
		if err := os.WriteFile(other, []byte("unrelated"), 0o600); err != nil {
			t.Fatal(err)
		}
		select {
		case <-w.Changes():
			t.Fatal("a write to another file in the folder was reported")
		case <-time.After(300 * time.Millisecond):
		}
	}

	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-w.Done():
	default:
		t.Fatal("Done is open after Close")
	}
	if err := w.Err(); err != nil {
		t.Fatalf("a closed watch reports %v", err)
	}
}
