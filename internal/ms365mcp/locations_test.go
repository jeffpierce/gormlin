package ms365mcp

import (
	"path/filepath"
	"strings"
	"testing"
)

// The Microsoft 365 sign-in store sits beside the data root, not in it; the
// read boundary takes it from here.
func TestCredentialLocationsNamesTheAuthStoreBesideTheDataRoot(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	got := CredentialLocations(root)
	if len(got) == 0 || got[0] != NewLayout(root).AuthDir {
		t.Fatalf("CredentialLocations=%v", got)
	}
	if rel, err := filepath.Rel(root, got[0]); err != nil || !strings.HasPrefix(rel, "..") {
		t.Fatalf("auth store %s is inside the data root (rel %q); it should be the one beside it", got[0], rel)
	}
}
