// Package homestest opens homes for a test and closes them before the test's temporary directory is removed.
//
// The jobs store saves its active set (jobs-index/active.json, then removes jobs-index/active.pending) on its own
// goroutine about 100 ms after the last job change. A test that never closes its homes returns while that save is
// still due, and the save lands while testing's TempDir cleanup is emptying the directory. On Windows the cleanup
// then fails with "The directory is not empty." A production start does not hit this: composition flushes the set
// and closes the homes at shutdown. Tests must do the same, so they open homes here.
package homestest

import (
	"context"
	"log/slog"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
)

// flushWait bounds the wait for the active set's save at cleanup. Windows runners' fsyncs are slow (one save
// syncs the set and removes the marker), so it is generous; a save that still has not landed fails the test.
const flushWait = 10 * time.Second

// Open opens homes on root like homes.Open, and registers a cleanup that waits for the jobs store's active set to
// be saved and then closes the homes. Call it after t.TempDir() made root: cleanups run last-registered first, so
// this one runs after every cleanup the test adds later (the homes' owners close first) and before the directory
// is removed. A save that does not land, or a close the store refuses because an operation is still running, is
// a test error with its cause: either one means the test left work writing into its directory.
func Open(t testing.TB, root string, log *slog.Logger) (*homes.Homes, error) {
	t.Helper()
	h, err := homes.Open(root, log)
	if err != nil {
		return nil, err
	}
	t.Cleanup(func() {
		if err := h.Jobs.FlushActiveSet(flushWait); err != nil {
			t.Errorf("save the jobs active set before the temporary directory is removed: %v", err)
		}
		ctx, cancel := context.WithTimeout(context.Background(), flushWait)
		defer cancel()
		if err := h.CloseWithin(ctx); err != nil {
			t.Errorf("close the homes before the temporary directory is removed: %v", err)
		}
	})
	return h, nil
}
