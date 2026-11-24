package joblifecycle

import (
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/filestore"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

type dropCounter struct {
	Uncached
	fails, drops int
}

func (d *dropCounter) JobDropped(string, bool) error {
	d.drops++
	if d.fails > 0 {
		d.fails--
		return errors.New("the owner is busy")
	}
	return nil
}

func finishFixture(t *testing.T) (*Service, *jobfiles.Store, *dropCounter) {
	t.Helper()
	files, err := filestore.New(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	jobs := jobfiles.New(files, nil)
	owner := &dropCounter{}
	svc := New(jobs, nil)
	if err = svc.Register("command", owner); err != nil {
		t.Fatal(err)
	}
	if err = jobs.Write(jobfiles.Job{ID: "job", Kind: "command", State: jobfiles.StateDone}); err != nil {
		t.Fatal(err)
	}
	return svc, jobs, owner
}

// FinishArchive repeats the archive of a job that is already in the archive and finishes what the first attempt left.
func TestFinishArchiveFinishesAnArchiveThatStoppedAfterTheMove(t *testing.T) {
	svc, jobs, owner := finishFixture(t)
	owner.fails = 1
	if err := svc.Archive("job", "sweep"); err == nil {
		t.Fatal("the owner's failure was not reported")
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || !archived {
		t.Fatalf("the envelope should be in the archive: %v %v", archived, err)
	}
	calls := 0
	cause := errors.New("detached result")
	rule := func(job jobfiles.Job) error {
		calls++
		if lease, err := jobs.BeginPlacement(job.ID); err == nil {
			lease.Release()
			t.Error("finish rule outside lease")
		}
		return cause
	}
	if err := svc.FinishArchive("job", "sweep", rule); !errors.Is(err, ErrNoLongerEligible) || !errors.Is(err, cause) || owner.drops != 1 || calls != 1 {
		t.Fatalf("finish refusal=%v calls=%d drops=%d", err, calls, owner.drops)
	}
	cause = nil
	if err := svc.FinishArchive("job", "sweep", rule); err != nil {
		t.Fatalf("finishing was refused: %v", err)
	}
	if calls != 2 || owner.drops != 2 {
		t.Fatalf("the owner was asked to drop %d times, want 2 (the failed one and the finish)", owner.drops)
	}
}

// A job that is not in the archive right now is refused with a typed reason and not moved: a person restored it.
func TestFinishArchiveRefusesAJobThatIsNotArchived(t *testing.T) {
	svc, jobs, owner := finishFixture(t)
	rule := func(jobfiles.Job) error { t.Fatal("rule ran for wrong home"); return nil }
	if err := svc.FinishArchive("job", "sweep", rule); !errors.Is(err, ErrNoLongerEligible) || !errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a hot job: %v, want ErrNotArchived", err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || archived || owner.drops != 0 {
		t.Fatalf("the refusal moved something: archived=%v drops=%d %v", archived, owner.drops, err)
	}
	if err := svc.Archive("job", "person"); err != nil {
		t.Fatal(err)
	}
	if err := svc.Unarchive("job", "person"); err != nil {
		t.Fatal(err)
	}
	if err := svc.FinishArchive("job", "sweep", rule); !errors.Is(err, ErrNoLongerEligible) || !errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a restored job: %v, want ErrNotArchived", err)
	}
	if _, archived, _ := jobs.ReadRetained("job"); archived {
		t.Fatal("a restored job was moved back into the archive")
	}
	if err := svc.FinishArchive("missing", "sweep", rule); err == nil || errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a missing job should say it is missing, got %v", err)
	}
}

type archiveGuard struct {
	dropCounter
	refuse func(jobfiles.Job) error
}

func (g *archiveGuard) RefuseArchive(job jobfiles.Job) error { return g.refuse(job) }

func TestManualArchiveReturnsOwnerRefusalUnderLease(t *testing.T) {
	_, jobs, _ := finishFixture(t)
	svc := New(jobs, nil)
	cause := errors.New("result evidence unreadable")
	calls := 0
	owner := &archiveGuard{refuse: func(job jobfiles.Job) error {
		calls++
		if lease, err := jobs.BeginPlacement(job.ID); err == nil {
			lease.Release()
			t.Error("owner checked outside placement lease")
		}
		return cause
	}}
	if err := svc.Register("command", owner); err != nil {
		t.Fatal(err)
	}
	if err := svc.Archive("job", "operator"); !errors.Is(err, cause) || err.Error() != cause.Error() {
		t.Errorf("manual refusal = %v", err)
	}
	if _, archived, err := jobs.ReadRetained("job"); err != nil || archived || owner.drops != 0 || calls != 1 {
		t.Fatalf("archived=%v drops=%d calls=%d err=%v", archived, owner.drops, calls, err)
	}
}
