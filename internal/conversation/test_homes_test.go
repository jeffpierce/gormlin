package conversation

import (
	"os"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// openTestHomes opens homes on a new temporary directory and, before that directory is removed, waits for the
// jobs store's saved active set and closes the homes. The jobs store saves its active set (jobs-index/) on its own
// goroutine about 100 ms after the last job change; a save that lands while RemoveAll is emptying the directory
// fails the test with "directory not empty". The cleanup is registered right after the directory, so it runs after
// every cleanup the test adds later and just before RemoveAll.
func openTestHomes(t *testing.T) (string, *homes.Homes) {
	t.Helper()
	root := t.TempDir()
	h, err := homes.Open(root, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("save the jobs active set before the temporary directory is removed: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close the homes: %v", err)
		}
	})
	return root, h
}

// openTestHomesKept is openTestHomes on a directory it removes itself, so a test that
// finds a worker still running in it can leave it: when keep reports true at cleanup,
// the homes are neither flushed nor closed and the directory stays, named in the log.
func openTestHomesKept(t *testing.T, keep func() bool) (string, *homes.Homes) {
	t.Helper()
	root, err := os.MkdirTemp("", "gormlin-conversation-test-")
	if err != nil {
		t.Fatal(err)
	}
	h, err := homes.Open(root, nil)
	if err != nil {
		os.RemoveAll(root)
		t.Fatal(err)
	}
	t.Cleanup(func() {
		if keep() {
			t.Logf("left the test homes in place for a worker still running in them: %s", root)
			return
		}
		if err := h.Jobs.FlushActiveSet(5 * time.Second); err != nil {
			t.Errorf("save the jobs active set before the temporary directory is removed: %v", err)
		}
		if err := h.Close(); err != nil {
			t.Errorf("close the homes: %v", err)
		}
		if err := os.RemoveAll(root); err != nil {
			t.Errorf("remove the test homes: %v", err)
		}
	})
	return root, h
}
