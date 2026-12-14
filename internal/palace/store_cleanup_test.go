package palace

// store_cleanup_test.go - every store a test opens is closed by the time the
// test ends. An open store can still write its directory after the test body
// returns: Open starts the citation sweep and its retry loop, and those write
// the catalog (_gormlin-meta.gob) on their own goroutine. Left open, that write
// races t.TempDir's removal and fails the test on Windows with "TempDir
// RemoveAll cleanup: The directory is not empty". Close stops that work. It is
// idempotent, so a test's own Close or defer still runs first without harm.

import "testing"

// closeOnCleanup registers a Close for s that runs when the test ends, which is
// before t.Cleanup removes the directory the store was opened on: cleanups run
// last-in, first-out, and the directory's removal was registered when the
// directory was created. Call it right where the store is opened, passing the
// store by value, so a later reassignment of the variable cannot hide the store
// opened here. A nil store is ignored.
func closeOnCleanup(t *testing.T, s *Store) {
	t.Helper()
	if s == nil {
		return
	}
	t.Cleanup(func() { _ = s.Close() })
}
