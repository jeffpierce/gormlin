//go:build !windows

package fs

import (
	"errors"
	"path/filepath"
	"testing"
)

// A failed directory flush after a rename is reported as uncertain, not as
// "nothing changed".
func TestSyncParentFailureIsUncertain(t *testing.T) {
	var uncertain *publicationUncertain
	err := syncParent(filepath.Join(t.TempDir(), "missing", "f"))
	if !errors.As(err, &uncertain) {
		t.Fatalf("err = %v, want publicationUncertain", err)
	}
}
