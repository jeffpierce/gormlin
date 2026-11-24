package storagesweep

import (
	"fmt"
	"os"
	"path/filepath"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// verdict is what the never-touch list says about one job just before it is moved.
type verdict struct {
	reason  string // why the job is left alone; empty when it may be moved
	changed bool   // the file is no longer what was listed (moved, deleted, written again): not worth a count
}

// guardFresh reads the command job again from its file and applies the never-touch list to what is there now. The list
// of candidates was made from the in-memory index at the start of the pass and may be minutes old; nothing in it
// is trusted. A job that was written after the cutoff (a retried job) or is gone is skipped
// quietly. An error means a check could not be made, and the job is left alone too.
func (p *pass) guardFresh(listed jobfiles.Job, cutoff time.Time) (jobfiles.Job, verdict, error) {
	fresh, err := p.s.cfg.Jobs.Read(listed.ID)
	switch {
	case jobfiles.IsMissing(err):
		return fresh, verdict{changed: true}, nil
	case err != nil:
		return fresh, verdict{}, fmt.Errorf("read the job before moving it: %w", err)
	case fresh.Kind != seam.StorageKindCommand || jobTime(fresh).After(cutoff) || p.writtenSince(fresh.ID, cutoff):
		return fresh, verdict{changed: true}, nil
	case !finished(fresh.State):
		return fresh, verdict{reason: notFinishedReason(fresh.State)}, nil
	}
	reason, err := p.commandResultGuard(fresh)
	return fresh, verdict{reason: reason}, err
}

// writtenSince says whether the job's file was modified after cutoff. A write moves it with the job's own time; a job a
// person restored from the archive gets the restore time (jobfiles sets it), so a restored old job is not archived
// again until it has been back for the whole threshold. A file that cannot be examined counts as not written: the read
// just before this one succeeded.
func (p *pass) writtenSince(id string, cutoff time.Time) bool {
	info, err := os.Stat(filepath.Join(p.s.cfg.Files.Root(), filepath.FromSlash(jobfiles.Folder), id+".json"))
	return err == nil && info.ModTime().After(cutoff)
}

func jobTime(job jobfiles.Job) time.Time {
	if job.UpdatedAt.IsZero() {
		return job.CreatedAt
	}
	return job.UpdatedAt
}

// stillDue is the eligibility rule the lifecycle runs under the placement lock, right before the move: a command job,
// finished, not written after the cutoff by its own time or its file's (a restore sets the file's). It only
// reads, as the lifecycle requires.
func (p *pass) stillDue(cutoff time.Time) func(jobfiles.Job) error {
	return func(job jobfiles.Job) error {
		switch {
		case job.Kind != seam.StorageKindCommand:
			return fmt.Errorf("it is a %s job", job.Kind)
		case !finished(job.State):
			return fmt.Errorf("it is %s now", job.State)
		case jobTime(job).After(cutoff):
			return fmt.Errorf("it was written at %s, after the age cutoff", jobTime(job).Format(time.RFC3339))
		case p.writtenSince(job.ID, cutoff):
			return fmt.Errorf("its file was written or restored after the age cutoff")
		}
		return nil
	}
}

// commandResultGuard keeps a command job that still owes its result to a parent conversation. The evidence is the
// job's own file (jobs.Store.ResultOwed): the delivery is written in the same write that ends the waiter, so no
// queue that is capped, late or lost can hide it, and a wake enrolled by an earlier run counts only once the
// parent's transcript shows it.
func (p *pass) commandResultGuard(job jobfiles.Job) (string, error) {
	owed, why, err := p.s.cfg.Owed.ResultOwed(p.ctx, job)
	if err != nil {
		return "", err
	}
	if owed {
		p.s.cfg.Log.Debug("storage sweep: command job kept, its result is still owed", "module", "storage", "job_id", job.ID, "cause", why)
		return seam.StorageSkipUndeliveredResult, nil
	}
	return "", nil
}

// itemBytes is the disk space of one job in folder: its envelope and every declared sidecar (a file or a folder).
func (p *pass) itemBytes(folder, id string) int64 {
	var total int64
	base := filepath.Join(p.s.cfg.Files.Root(), filepath.FromSlash(folder), id)
	for _, ext := range append([]string{".json"}, jobfiles.Sidecars...) {
		total += sizeOf(base + ext)
	}
	return total
}

func sizeOf(path string) int64 {
	info, err := os.Stat(path)
	if err != nil {
		return 0
	}
	if !info.IsDir() {
		return info.Size()
	}
	var total int64
	_ = filepath.WalkDir(path, func(_ string, entry os.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return nil
		}
		if info, infoErr := entry.Info(); infoErr == nil {
			total += info.Size()
		}
		return nil
	})
	return total
}
