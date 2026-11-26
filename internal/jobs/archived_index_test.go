package jobs

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archiveRig struct {
	t     *testing.T
	h     *homes.Homes
	s     *Store
	logs  *bytes.Buffer
	stamp time.Time
}

func newArchiveRig(t *testing.T) *archiveRig {
	t.Helper()
	logs := &bytes.Buffer{}
	log := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	h, err := homes.Open(t.TempDir(), log)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = h.Close() })
	return &archiveRig{t: t, h: h, s: NewStore(h, log), logs: logs, stamp: time.Now().UTC()}
}

// command saves a finished command job started by a DAG run (run "" for none).
func (r *archiveRig) command(id, run string, age int) {
	r.t.Helper()
	target := seam.JobTarget{JobID: seam.OpaqueID(id), JobAttemptID: "attempt"}
	rec := seam.JobRecord{JobTarget: target, ReceiptID: "receipt", State: seam.JobTerminal, Outcome: seam.JobSucceeded,
		CreatedAt: r.stamp.Add(time.Duration(age) * time.Minute), UpdatedAt: r.stamp}
	rec.Producer.HostID = "host"
	if run != "" {
		rec.Producer.Upstream = &seam.JobUpstream{RunID: seam.OpaqueID(run), TaskID: "task"}
	}
	if err := r.s.save(body{Record: rec}); err != nil {
		r.t.Fatal(err)
	}
}

func ids(records []seam.JobRecord) string {
	out := make([]string, len(records))
	for i, rec := range records {
		out[i] = string(rec.JobID)
	}
	return strings.Join(out, ",")
}

// A command job the storage sweep archived is still a job the person ran: the job list and a DAG run's jobs (the
// run's artifact evidence is built from them) show it, once, whether it is hot or archived.
func TestArchivedCommandJobsStayInTheJobListAndARunsJobs(t *testing.T) {
	r := newArchiveRig(t)
	ctx := context.Background()
	r.command("a", "run1", 1)
	r.command("b", "run1", 2)
	r.command("c", "run2", 3)
	if err := r.h.Jobs.Archive("a"); err != nil {
		t.Fatal(err)
	}
	if err := r.h.Jobs.Archive("c"); err != nil {
		t.Fatal(err)
	}
	forRun, err := r.s.JobsForRun(ctx, "run1")
	if err != nil || ids(forRun) != "a,b" {
		t.Fatalf("the run's jobs lost the archived one: %q %v", ids(forRun), err)
	}
	list, err := r.s.List(ctx, seam.JobListQuery{HostID: "host"})
	if err != nil || ids(list.Jobs) != "c,b,a" {
		t.Fatalf("the job list lost an archived job: %q %v", ids(list.Jobs), err)
	}
	page, err := r.s.List(ctx, seam.JobListQuery{HostID: "host", Limit: 2})
	if err != nil || ids(page.Jobs) != "c,b" || page.NextCursor != "b" {
		t.Fatalf("paging over archived jobs: %q cursor=%q %v", ids(page.Jobs), page.NextCursor, err)
	}
	// Restored: listed once, from the hot folder.
	if err := r.h.Jobs.Unarchive("a"); err != nil {
		t.Fatal(err)
	}
	if forRun, err = r.s.JobsForRun(ctx, "run1"); err != nil || ids(forRun) != "a,b" {
		t.Fatalf("a restored job is listed wrongly: %q %v", ids(forRun), err)
	}
	// Deleted from the archive: gone from the list too.
	if err := r.h.Jobs.Delete("c", "test"); err != nil {
		t.Fatal(err)
	}
	if list, err = r.s.List(ctx, seam.JobListQuery{HostID: "host"}); err != nil || ids(list.Jobs) != "b,a" {
		t.Fatalf("a deleted archived job is still listed: %q %v", ids(list.Jobs), err)
	}
}

// The archive is read once per process: the first call fills the jobs-by-run index from it; a job written since is
// in the index from its write, so a later call neither lists nor opens the archive again (gormlin_bugs:270).
func TestArchivedJobsAreOpenedOncePerProcess(t *testing.T) {
	r := newArchiveRig(t)
	ctx := context.Background()
	for i := 0; i < 5; i++ {
		r.command(fmt.Sprintf("j%d", i), "run1", i)
		if err := r.h.Jobs.Archive(fmt.Sprintf("j%d", i)); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := r.s.JobsForRun(ctx, "run1"); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(r.logs.String(), "archived command jobs read for the job list") || !strings.Contains(r.logs.String(), "read=5") {
		t.Fatalf("the first call should read the 5 archived jobs:\n%s", r.logs.String())
	}
	r.logs.Reset()
	r.command("j5", "run1", 5)
	if err := r.h.Jobs.Archive("j5"); err != nil {
		t.Fatal(err)
	}
	got, err := r.s.JobsForRun(ctx, "run1")
	if err != nil || len(got) != 6 || strings.Contains(r.logs.String(), "archived command jobs read") {
		t.Fatalf("the run's jobs should come from the index, the new one included, without reading the archive: %d jobs %v\n%s", len(got), err, r.logs.String())
	}
}

// The list index must not open the body of an archived job of another kind: a goal or DAG file can be 16 MB. Here the
// archived child file is cut off after its header, so any attempt to decode the whole envelope would fail and log.
func TestArchiveIndexDoesNotOpenBodiesOfOtherKinds(t *testing.T) {
	r := newArchiveRig(t)
	ctx := context.Background()
	for _, id := range []string{"kid1", "kid2"} {
		if err := r.h.Jobs.Write(jobfiles.Job{ID: id, Kind: "child", State: jobfiles.StateDone, Body: []byte(`{"filler":"` + strings.Repeat("x", 200<<10) + `"}`)}); err != nil {
			t.Fatal(err)
		}
		if err := r.h.Jobs.Archive(id); err != nil {
			t.Fatal(err)
		}
		// Archive files the envelope under its month folder (jobs/archive/child/<YYYY-MM>/).
		paths, err := filepath.Glob(filepath.Join(r.h.Files.Root(), "jobs", "archive", "child", "*", id+".json"))
		if err != nil || len(paths) != 1 {
			t.Fatalf("archived envelope of %s: %v %v", id, paths, err)
		}
		if err := os.Truncate(paths[0], 20<<10); err != nil {
			t.Fatal(err)
		}
	}
	r.command("cmd1", "", 1)
	if err := r.h.Jobs.Archive("cmd1"); err != nil {
		t.Fatal(err)
	}
	r.logs.Reset()
	found, _, err := r.s.archivedRecords(ctx)
	if err != nil || len(found) != 1 {
		t.Fatalf("expected just the archived command job: %d %v", len(found), err)
	}
	if strings.Contains(r.logs.String(), "unreadable") {
		t.Fatalf("an archived job of another kind was decoded:\n%s", r.logs.String())
	}
	if _, listed := r.s.archived.foreign["kid1"]; listed {
		t.Fatalf("an archived child was listed by the command index (only jobs/archive/command is read): %v", r.s.archived.foreign)
	}
	r.logs.Reset()
	if _, _, err := r.s.archivedRecords(ctx); err != nil || strings.Contains(r.logs.String(), "read=") {
		t.Fatalf("the second pass opened something again:\n%s", r.logs.String())
	}
}
