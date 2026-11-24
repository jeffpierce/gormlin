package joblifecycle

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// ArchiveIf runs the caller's rule on the envelope as it is under the placement lock, right before the move.
func TestArchiveIfMovesOnlyWhatTheRuleStillAllows(t *testing.T) {
	svc, jobs, owner := finishFixture(t)
	var seen []string
	allow := func(job jobfiles.Job) error { seen = append(seen, job.ID+":"+job.State); return nil }
	refuse := func(jobfiles.Job) error { return errors.New("it was restored") }

	if err := svc.ArchiveIf("job", "sweep", refuse); !errors.Is(err, ErrNoLongerEligible) {
		t.Fatalf("a job the rule refuses = %v, want ErrNoLongerEligible", err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || archived || owner.drops != 0 {
		t.Fatalf("a refused job moved or its owner was told: archived=%v drops=%d err=%v", archived, owner.drops, err)
	}
	if err := svc.ArchiveIf("job", "sweep", allow); err != nil {
		t.Fatal(err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || !archived || owner.drops != 1 || len(seen) == 0 || seen[0] != "job:"+jobfiles.StateDone {
		t.Fatalf("an allowed job was not archived once: archived=%v drops=%d seen=%v err=%v", archived, owner.drops, seen, err)
	}
	// Already archived (by a person, say): nothing to decide and nothing to repeat.
	if err := svc.ArchiveIf("job", "sweep", allow); !errors.Is(err, ErrNoLongerEligible) {
		t.Fatalf("an archived job = %v, want ErrNoLongerEligible", err)
	}
	if err := svc.ArchiveIf("job", "sweep", nil); err == nil {
		t.Fatal("ArchiveIf without a rule must refuse")
	}
}

// With an owner whose drop is deferred, the rule runs again once the placement lease is held, so a change that lands
// between the first look and the lease still stops the move.
func TestArchiveIfRunsTheRuleAgainUnderThePlacementLease(t *testing.T) {
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	if err = jobs.Write(jobfiles.Job{ID: "late", Kind: "fixture", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	svc := New(jobs, nil)
	if err = svc.Register("fixture", &deferredRestoreFixture{service: svc, notified: make(chan error, 2)}); err != nil {
		t.Fatal(err)
	}
	calls := 0
	rule := func(jobfiles.Job) error {
		calls++
		if calls == 2 {
			return errors.New("restored after the first look")
		}
		return nil
	}
	if err = svc.ArchiveIf("late", "sweep", rule); !errors.Is(err, ErrNoLongerEligible) {
		t.Fatalf("a job the rule refuses under the lease = %v, want ErrNoLongerEligible (rule calls: %d)", err, calls)
	}
	if _, archived, err := jobs.ReadRetained("late"); err != nil || archived {
		t.Fatalf("the job moved although the rule refused it under the lease: archived=%v err=%v", archived, err)
	}
}
