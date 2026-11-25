package conversation

import (
	"context"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// The roster lists active assignments only, so it never opens the archive: an
// archived job it would not show cannot fail it or slow it. On 0.1.542 the scan
// opened all 10,826 archived jobs at boot and the first read took 96 s. A job in
// both homes is still refused (TestWorkerRosterScopesPendingRetainedDamage/duplicate).
func TestWorkerRosterDoesNotOpenTheArchive(t *testing.T) {
	ctx := context.Background()
	owners := []seam.WorkProducerIdentity{rosterOwner("p", "a", "parent-a")}
	s, h := rosterPrincipalFixture(t, owners)
	archive := filepath.Join(h.Files.Root(), "jobs", "archive", childJobKind)
	if err := os.MkdirAll(archive, 0o700); err != nil {
		t.Fatal(err)
	}
	// A canonical name with bytes that are not a job: opening it would be a read failure.
	broken := filepath.Join(archive, string(seam.NewOpaqueID())+".json")
	if err := os.WriteFile(broken, []byte("{not a job"), 0o600); err != nil {
		t.Fatal(err)
	}
	page, err := s.ReadWorkerRoster(ctx, "p", "", "", 10)
	if err != nil {
		t.Fatalf("an archived file the roster does not show failed the roster: %v", err)
	}
	if len(page.Rows) != 1 {
		t.Fatalf("roster rows = %d, want the one active assignment", len(page.Rows))
	}
	_, counts, err := h.Jobs.ScanRetainedHot(ctx, childJobKind, func(jobfiles.RetainedEntry) error { return nil })
	if err != nil || counts.ArchivedSkipped != 1 {
		t.Fatalf("hot scan err=%v archived_skipped=%d, want the archived file named and not opened", err, counts.ArchivedSkipped)
	}
}
