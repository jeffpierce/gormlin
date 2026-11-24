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
	if err := svc.FinishArchive("job", "sweep"); err != nil {
		t.Fatalf("finishing was refused: %v", err)
	}
	if owner.drops != 2 {
		t.Fatalf("the owner was asked to drop %d times, want 2 (the failed one and the finish)", owner.drops)
	}
}

// A job that is not in the archive right now is refused with a typed reason and not moved: a person restored it.
func TestFinishArchiveRefusesAJobThatIsNotArchived(t *testing.T) {
	svc, jobs, owner := finishFixture(t)
	if err := svc.FinishArchive("job", "sweep"); !errors.Is(err, jobfiles.ErrNotArchived) {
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
	if err := svc.FinishArchive("job", "sweep"); !errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a restored job: %v, want ErrNotArchived", err)
	}
	if _, archived, _ := jobs.ReadRetained("job"); archived {
		t.Fatal("a restored job was moved back into the archive")
	}
	if err := svc.FinishArchive("missing", "sweep"); err == nil || errors.Is(err, jobfiles.ErrNotArchived) {
		t.Fatalf("a missing job should say it is missing, got %v", err)
	}
}
