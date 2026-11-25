package jobfiles

import (
	"context"
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
)

func TestScanRetainedStrictStreamingAndProblems(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	for i := 0; i < 505; i++ {
		job := Job{ID: fmt.Sprintf("entry-%03d", i), Kind: "synthetic", State: StateDone}
		if err = store.Write(job); err != nil {
			t.Fatal(err)
		}
		if i%2 == 0 {
			if err = store.Archive(job.ID); err != nil {
				t.Fatal(err)
			}
		}
	}
	if err = files.WriteJSON(KindFolder("synthetic")+"/.hidden.json", Job{ID: ".hidden", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err = files.WriteJSON(KindFolder("synthetic")+"/broken.json", "not an envelope"); err != nil {
		t.Fatal(err)
	}
	if err = files.WriteJSON(KindArchiveFolder("synthetic")+"/entry-001.json", Job{ID: "entry-001", Kind: "synthetic", State: StateDone}); err != nil {
		t.Fatal(err)
	}
	if err = files.WriteJSON(KindFolder("synthetic")+"/invalid name.json", Job{}); err != nil {
		t.Fatal(err)
	}
	var valid, ambiguous, unreadable, invalid int
	stamp, err := store.ScanRetained(ctx, func(entry RetainedEntry) error {
		switch entry.Problem {
		case "":
			valid++
		case RetainedAmbiguous:
			ambiguous++
		case RetainedUnreadable:
			unreadable++
		case RetainedInvalidIdentity:
			invalid++
			if entry.ID != "" {
				t.Fatal("invalid filename exposed as trusted ID")
			}
		default:
			t.Fatalf("unexpected problem %s", entry.Problem)
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if stamp != store.RetainedStamp() || valid != 505 || ambiguous != 2 || unreadable != 1 || invalid != 1 {
		t.Fatalf("scan mismatch valid=%d ambiguous=%d unreadable=%d invalid=%d", valid, ambiguous, unreadable, invalid)
	}
}

func TestRetainedStampTracksWriteReplaceMoveAndDelete(t *testing.T) {
	ctx := context.Background()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	store := New(files, nil)
	job := Job{ID: "one", Kind: "synthetic", State: StateDone}
	stamp := store.RetainedStamp()
	check := func() {
		t.Helper()
		next := store.RetainedStamp()
		if next == stamp {
			t.Fatal("retained content stamp did not advance")
		}
		stamp = next
	}
	if err = store.Write(job); err != nil {
		t.Fatal(err)
	}
	check()
	job, _, err = store.ReadRetained(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	job.Title = "replacement"
	if err = store.Write(job); err != nil {
		t.Fatal(err)
	}
	check()
	job, _, err = store.ReadRetained(job.ID)
	if err != nil {
		t.Fatal(err)
	}
	next := job
	next.Title = "exact replacement"
	matched, err := store.ReplaceActiveIfUnchanged(ctx, job, next)
	if err != nil || !matched {
		t.Fatalf("replacement: %v %v", matched, err)
	}
	check()
	_, err = store.ScanRetained(ctx, func(entry RetainedEntry) error {
		current, readErr := store.Read(entry.ID)
		if readErr != nil {
			return readErr
		}
		current.Title = "changed during scan"
		return store.Write(current)
	})
	// The visitor wrote a job meanwhile: that moves the stamp, and the scan reports what it visited.
	if err != nil {
		t.Fatalf("a write during the scan failed it: %v", err)
	}
	check()
	if err = store.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	check()
	if err = store.Unarchive(job.ID); err != nil {
		t.Fatal(err)
	}
	check()
	if err = store.Delete(job.ID, "fixture"); err != nil {
		t.Fatal(err)
	}
	check()
}
