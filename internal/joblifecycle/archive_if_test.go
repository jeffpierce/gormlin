package joblifecycle

import (
	"errors"
	"os"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

// ArchiveIf runs the caller's rule on the envelope as it is under the placement lock, right before the move.
func TestArchiveIfMovesOnlyWhatTheRuleStillAllows(t *testing.T) {
	svc, jobs, owner := finishFixture(t)
	var seen []string
	allow := func(job jobfiles.Job) error { seen = append(seen, job.ID+":"+job.State); return nil }
	refusal := &os.PathError{Op: "read", Path: "restore stamp", Err: os.ErrPermission}
	refuse := func(jobfiles.Job) error { return refusal }

	if err := svc.ArchiveIf("job", "sweep", refuse); !errors.Is(err, ErrNoLongerEligible) || !errors.Is(err, refusal) {
		t.Fatalf("a job the rule refuses = %v, want ErrNoLongerEligible", err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || archived || owner.drops != 0 {
		t.Fatalf("a refused job moved or its owner was told: archived=%v drops=%d err=%v", archived, owner.drops, err)
	}
	if err := svc.ArchiveIf("job", "sweep", allow); err != nil {
		t.Fatal(err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || !archived || owner.drops != 1 || len(seen) != 1 || seen[0] != "job:"+jobfiles.StateDone {
		t.Fatalf("an allowed job was not archived once: archived=%v drops=%d seen=%v err=%v", archived, owner.drops, seen, err)
	}
	// Already archived (by a person, say): nothing to decide and nothing to repeat.
	if err := svc.ArchiveIf("job", "sweep", allow); !errors.Is(err, ErrNoLongerEligible) || len(seen) != 1 {
		t.Fatalf("already archived: refusal=%v rule calls=%d", err, len(seen))
	}
	if err := svc.ArchiveIf("job", "sweep", nil); err == nil {
		t.Fatal("ArchiveIf without a rule must refuse")
	}
}

func TestArchiveIfRunsTheRuleOnceUnderThePlacementLease(t *testing.T) {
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
		if lease, err := jobs.BeginPlacement("late"); err == nil {
			lease.Release()
			t.Error("rule ran before acquiring the lease")
		}
		return nil
	}
	if err := svc.ArchiveIf("late", "sweep", rule); err != nil || calls != 1 {
		t.Fatalf("rule calls=%d err=%v", calls, err)
	}
}
