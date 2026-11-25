package joblifecycle

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type archivedFixture struct {
	svc    *Service
	jobs   *jobfiles.Store
	now    time.Time
	guards int
	seen   bool // a guard saw an unattended delete
	refuse error
	during func() // runs inside the guard, the moment evidence is being verified
}

func newArchivedFixture(t *testing.T) *archivedFixture {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	f := &archivedFixture{jobs: jobfiles.New(files, nil), now: time.Date(2026, 11, 1, 12, 0, 0, 0, time.UTC)}
	f.jobs.UseClock(func() time.Time { return f.now })
	f.svc = New(f.jobs, nil)
	if err = f.svc.Register("dag", Uncached{}); err != nil {
		t.Fatal(err)
	}
	if err = f.svc.RegisterDeleteGuard("dag", func(ctx context.Context, _ jobfiles.Job) error {
		f.guards++
		f.seen = f.seen || jobfiles.UnattendedDelete(ctx)
		if f.during != nil {
			f.during()
		}
		return f.refuse
	}); err != nil {
		t.Fatal(err)
	}
	if err = f.jobs.Write(jobfiles.Job{ID: "one", Kind: "dag", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	return f
}

// DeleteArchived removes a job only if it is archived right now and was archived before the cutoff. The placement is
// decided in the delete itself, under the locks that place the job; every refusal leaves the job as it was.
func TestDeleteArchivedChecksPlacementAndAgeItself(t *testing.T) {
	ctx := context.Background()
	f := newArchivedFixture(t)
	cutoff := f.now.Add(time.Hour)
	if err := f.svc.DeleteArchived(ctx, "one", "sweep", cutoff); !errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("an active job = %v, want ErrNotArchived", err)
	}
	if f.guards != 0 {
		t.Fatal("a job that is not due ran the kind's guards")
	}
	if _, err := f.jobs.Read("one"); err != nil {
		t.Fatalf("an active job was removed: %v", err)
	}
	if err := f.svc.Archive("one", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.DeleteArchived(ctx, "one", "sweep", f.now); !errors.Is(err, jobfiles.ErrArchivedTooRecently) {
		t.Fatalf("a job archived at the cutoff = %v, want ErrArchivedTooRecently", err)
	}
	f.now = f.now.Add(31 * 24 * time.Hour)
	f.refuse = errors.New("its result is still owed")
	if err := f.svc.DeleteArchived(ctx, "one", "sweep", f.now.Add(-30*24*time.Hour)); err == nil || errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a guard's refusal did not stop the delete: %v", err)
	}
	if _, archived, err := f.jobs.ReadRetained("one"); err != nil || !archived {
		t.Fatalf("a refused delete changed the job: archived=%v %v", archived, err)
	}
	f.refuse = nil
	if err := f.svc.DeleteArchived(ctx, "one", "sweep", f.now.Add(-30*24*time.Hour)); err != nil {
		t.Fatalf("an archive older than the cutoff with no objection was not deleted: %v", err)
	}
	if !f.seen {
		t.Fatal("the guards did not see an unattended delete")
	}
	if _, _, err := f.jobs.ReadRetained("one"); !jobfiles.IsMissing(err) {
		t.Fatalf("the job is still there: %v", err)
	}
}

func TestArchiveMonthDeleteKeepsRestoredJob(t *testing.T) {
	f := newArchivedFixture(t)
	if err := f.svc.Archive("one", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := f.svc.Unarchive("one", "operator"); err != nil {
		t.Fatal(err)
	}
	var refusal seam.TypedError
	if err := f.svc.DeleteInArchiveMonth(context.Background(), "one", "operator", jobfiles.MonthOf(f.now)); !errors.As(err, &refusal) || refusal.Code != seam.CodeArchiveDeleteKept {
		t.Fatalf("delete from stale archived list: %v", err)
	}
	if _, err := f.jobs.Read("one"); err != nil {
		t.Fatalf("restored job is no longer readable: %v", err)
	}
}

// A person restores the job while the evidence is being verified, after the delete had seen it archived: the job is not removed.
func TestDeleteArchivedSurvivesARestoreDuringVerification(t *testing.T) {
	f := newArchivedFixture(t)
	if err := f.svc.Archive("one", "operator"); err != nil {
		t.Fatal(err)
	}
	f.now = f.now.Add(31 * 24 * time.Hour)
	f.during = func() {
		if err := f.jobs.Unarchive("one"); err != nil { // the placement moves under the guard, past the lifecycle's own lock
			t.Error(err)
		}
	}
	if err := f.svc.DeleteArchived(context.Background(), "one", "sweep", f.now.Add(-30*24*time.Hour)); err == nil {
		t.Fatal("a job restored during verification was reported deleted")
	}
	if _, archived, err := f.jobs.ReadRetained("one"); err != nil || archived {
		t.Fatalf("the restored job was lost or put back: archived=%v %v", archived, err)
	}
}
