package browser

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/browser/localfile"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// What a gate lets the page of a folder show: a credential entry and a link
// that leads out are counted, not named. A folder replaced since the gate
// opened it is not listed.
func TestGateListsOnlyTheEntriesTheAgentMayRead(t *testing.T) {
	base := t.TempDir()
	home, outside := filepath.Join(base, "home"), filepath.Join(base, "outside")
	t.Setenv("HOME", home)
	t.Setenv("USERPROFILE", home)
	for _, path := range []string{filepath.Join(home, "ordinary.txt"), filepath.Join(home, ".ssh", "id_test"), filepath.Join(outside, "o.txt")} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Symlink(outside, filepath.Join(home, "way-out")); err != nil {
		t.Skipf("symlinks unavailable: %v", err)
	}
	ctx := tools.WithReadBoundary(context.Background(), tools.NewReadBoundary([]string{home}, nil, tools.CredentialSources{}))
	var gate func(string, bool) (*localfile.Opened, error)
	f := &Family{GuardFileNavigation: func(_ context.Context, next func(string, bool) (*localfile.Opened, error)) { gate = next }}
	f.guardFileNavigation(ctx, "reload")
	folder, err := gate(fileTabURL(home), true)
	if err != nil {
		t.Fatal(err)
	}
	defer folder.Close()
	listing, err := folder.List()
	if err != nil {
		t.Fatal(err)
	}
	if len(listing.Entries) != 1 || listing.Entries[0].Name() != "ordinary.txt" || !strings.HasPrefix(listing.Notice, "2 entries lead outside") {
		t.Fatalf("listed %v, notice %q", listing.Entries, listing.Notice)
	}
	if err := os.Rename(home, home+"-aside"); err != nil {
		t.Skipf("an open folder cannot be renamed here: %v", err)
	}
	if err := os.Mkdir(home, 0o755); err != nil {
		t.Fatal(err)
	}
	if listing, err := folder.List(); err == nil {
		t.Fatalf("a replaced folder was listed: %+v", listing)
	}
}
