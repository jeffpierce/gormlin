package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Jobs panel's list must not wait for the archive: not for the first read of it, and not for another caller
// that is reading it (a DAG run's evidence, the warm-up). It shows what is in memory and the warm-up fills the rest.
func TestJobListNeverWaitsForTheArchive(t *testing.T) {
	r := newArchiveRig(t)
	ctx := context.Background()
	r.command("hot", "", 9)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("old%d", i)
		r.command(id, "run1", i)
		if err := r.h.Jobs.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	// Another caller is in the middle of reading the archive.
	r.s.archived.fill.Lock()
	done := make(chan seam.JobList, 1)
	go func() {
		list, err := r.s.List(ctx, seam.JobListQuery{HostID: "host"})
		if err != nil {
			t.Error(err)
		}
		done <- list
	}()
	select {
	case list := <-done:
		if ids(list.Jobs) != "hot" {
			t.Fatalf("a cold list shows the hot jobs only until the archive is read: %q", ids(list.Jobs))
		}
	case <-time.After(5 * time.Second):
		r.s.archived.fill.Unlock()
		t.Fatal("the job list waited behind a read of the archive")
	}
	r.s.archived.fill.Unlock()
	// The warm-up the list started reads the archive; then the list has every job.
	deadline := time.Now().Add(10 * time.Second)
	for {
		list, err := r.s.List(ctx, seam.JobListQuery{HostID: "host"})
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Jobs) == 5 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("the warm-up never completed the list: %q", ids(list.Jobs))
		}
		time.Sleep(20 * time.Millisecond)
	}
	for r.s.archived.warming.Load() { // the log buffer is not safe to read while the warm-up still writes to it
		time.Sleep(5 * time.Millisecond)
	}
	if !strings.Contains(r.logs.String(), "archived command jobs indexed") {
		t.Fatalf("the warm-up is not logged:\n%s", r.logs.String())
	}
	// A DAG run's evidence may wait for the read, and gets the archived jobs.
	if forRun, err := r.s.JobsForRun(ctx, "run1"); err != nil || len(forRun) != 4 {
		t.Fatalf("the run's evidence lost its archived jobs: %q %v", ids(forRun), err)
	}
}

// One recovery pass opens a bounded number of archived files; the next continues where it stopped, and a
// cancelled context stops it before it opens anything.
func TestArchivedRecoveryReadsAreBoundedPerPassAndStopWithTheContext(t *testing.T) {
	old := maxArchivedReadsPerPass
	maxArchivedReadsPerPass = 3
	t.Cleanup(func() { maxArchivedReadsPerPass = old })
	r := newArchiveRig(t)
	for i := 0; i < 7; i++ {
		id := fmt.Sprintf("j%d", i)
		r.command(id, "", i)
		if err := r.h.Jobs.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	cancelled, cancel := context.WithCancel(context.Background())
	cancel()
	if _, err := r.s.archivedDeliveryBodies(cancelled, map[seam.OpaqueID]bool{}); err == nil || len(r.s.archived.records) != 0 {
		t.Fatalf("a cancelled recovery pass must stop before opening anything: err=%v read=%d", err, len(r.s.archived.records))
	}
	for pass, want := range []int{3, 6, 7} {
		if _, err := r.s.archivedDeliveryBodies(context.Background(), map[seam.OpaqueID]bool{}); err != nil {
			t.Fatal(err)
		}
		if got := len(r.s.archived.records); got != want {
			t.Fatalf("after pass %d %d archived jobs were read, want %d", pass+1, got, want)
		}
	}
}

// A large archived file that does not start with a job envelope header is not read whole, is logged once with its
// cause, and is left alone by the next passes.
func TestAnUnrecognisedArchivedFileIsNotReadWholeAndNotRetried(t *testing.T) {
	r := newArchiveRig(t)
	ctx := context.Background()
	r.command("ok", "", 1)
	if err := r.h.Jobs.Archive("ok"); err != nil {
		t.Fatal(err)
	}
	junk := filepath.Join(r.h.Files.Root(), "jobs", "archive", "junk.json")
	if err := os.WriteFile(junk, []byte(strings.Repeat("not json at all ", 8<<10)), 0o600); err != nil {
		t.Fatal(err)
	}
	r.logs.Reset()
	for i := 0; i < 3; i++ {
		if _, err := r.s.archivedDeliveryBodies(ctx, map[seam.OpaqueID]bool{}); err != nil {
			t.Fatal(err)
		}
	}
	if n := strings.Count(r.logs.String(), "archived job result unreadable"); n != 1 {
		t.Fatalf("the unrecognised file was logged %d times, want once:\n%s", n, r.logs.String())
	}
	if !strings.Contains(r.logs.String(), "job envelope header") {
		t.Fatalf("the WARN carries no cause:\n%s", r.logs.String())
	}
}
