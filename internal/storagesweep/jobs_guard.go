package storagesweep

import (
	"encoding/json"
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

// guardFresh reads the job again from its file and applies the never-touch list to what is there now. The list
// of candidates was made from the in-memory index at the start of the pass and may be minutes old; nothing in it
// is trusted. A job that was written after the cutoff (a reopened run, a retried job) or is gone is skipped
// quietly. An error means a check could not be made, and the job is left alone too.
func (p *pass) guardFresh(kind string, listed jobfiles.Job, cutoff time.Time) (jobfiles.Job, verdict, error) {
	fresh, err := p.s.cfg.Jobs.Read(listed.ID)
	switch {
	case jobfiles.IsMissing(err):
		return fresh, verdict{changed: true}, nil
	case err != nil:
		return fresh, verdict{}, fmt.Errorf("read the job before moving it: %w", err)
	case fresh.Kind != kind || jobTime(fresh).After(cutoff):
		return fresh, verdict{changed: true}, nil
	}
	switch kind {
	case seam.StorageKindGoal:
		if !stoppedOrCompleted(fresh.State) {
			return fresh, verdict{reason: notFinishedReason(kind, fresh.State)}, nil
		}
		return fresh, verdict{}, nil
	case seam.StorageKindCommand:
		if !finished(fresh.State) {
			return fresh, verdict{reason: notFinishedReason(kind, fresh.State)}, nil
		}
		reason, err := p.commandResultGuard(fresh)
		return fresh, verdict{reason: reason}, err
	case seam.StorageKindChild:
		if !finished(fresh.State) {
			return fresh, verdict{reason: notFinishedReason(kind, fresh.State)}, nil
		}
		reason, err := p.childGuard(fresh)
		return fresh, verdict{reason: reason}, err
	case seam.StorageKindDAG:
		if !finished(fresh.State) {
			return fresh, verdict{reason: notFinishedReason(kind, fresh.State)}, nil
		}
		reason, err := p.dagRunGuard(fresh)
		return fresh, verdict{reason: reason}, err
	}
	return fresh, verdict{}, nil
}

func jobTime(job jobfiles.Job) time.Time {
	if job.UpdatedAt.IsZero() {
		return job.CreatedAt
	}
	return job.UpdatedAt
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

// childGuard keeps a child assignment that a run which is not finished still holds, and one whose result is
// still owed to its parent or whose delivery the conversation store cannot show.
func (p *pass) childGuard(job jobfiles.Job) (string, error) {
	held, err := p.heldByOpenRun(job.ID)
	if err != nil {
		return "", err
	}
	if held {
		return seam.StorageSkipParentNotTerminal, nil
	}
	review, err := p.s.cfg.Children.ArchivedJobDeliveryReview(p.ctx, job)
	if err != nil {
		return "", fmt.Errorf("check child result delivery: %w", err)
	}
	if review != "" {
		p.s.cfg.Log.Debug("storage sweep: child assignment kept, its result is still owed", "module", "storage", "job_id", job.ID, "cause", review)
		return seam.StorageSkipUndeliveredResult, nil
	}
	return "", nil
}

// dagBody is the part of a run's body the sweep reads: who it is, where it stands, what it holds, its goal.
type dagBody struct {
	RunID  string `json:"run_id"`
	State  string `json:"state"`
	GoalID string `json:"goal_id"`
	Tasks  []struct {
		State    string `json:"state"`
		Attempts []struct {
			WorkOriginID string `json:"work_origin_id"`
		} `json:"attempts"`
	} `json:"tasks"`
	Holds []struct {
		State string `json:"state"`
	} `json:"holds"`
}

func (p *pass) readDAG(id string) (dagBody, error) {
	full, err := p.s.cfg.Jobs.Read(id)
	if err != nil {
		return dagBody{}, fmt.Errorf("read DAG run %s: %w", id, err)
	}
	var body dagBody
	if err := json.Unmarshal(full.Body, &body); err != nil {
		return dagBody{}, fmt.Errorf("read DAG run %s: %w", id, err)
	}
	if body.RunID != id {
		return dagBody{}, fmt.Errorf("DAG run %s has the identity %q in its body", id, body.RunID)
	}
	return body, nil
}

// runsReadable confirms, once per pass, that every active DAG run file can be read. The hot index leaves an unreadable
// run out of its list, and a run that cannot be seen could be one that still holds a child, so while any is
// unreadable no child or run is archived.
func (p *pass) runsReadable() error {
	if !p.runsChecked {
		p.runsChecked = true
		_, _, err := p.s.cfg.Jobs.ScanRetainedHot(p.ctx, seam.StorageKindDAG, func(e jobfiles.RetainedEntry) error {
			if e.Problem != "" {
				return fmt.Errorf("%s is %s: %v", e.ID, e.Problem, e.Err)
			}
			return nil
		})
		if err != nil {
			p.runsErr = fmt.Errorf("a DAG run file cannot be read, so a run that still holds this job cannot be ruled out: %w", err)
		}
	}
	return p.runsErr
}

// heldByOpenRun says whether any run that is not finished right now has childID among its attempts. The runs are
// listed from the live index and each one's file is read as it is at this moment, never from a view made earlier
// in the pass, so a run reopened since the pass began still holds its children.
func (p *pass) heldByOpenRun(childID string) (bool, error) {
	if err := p.runsReadable(); err != nil {
		return false, err
	}
	runs, err := p.s.cfg.Jobs.ListEnvelopes(seam.StorageKindDAG)
	if err != nil {
		return false, fmt.Errorf("list DAG runs: %w", err)
	}
	for _, run := range runs {
		if finished(run.State) {
			continue
		}
		body, err := p.readDAG(run.ID)
		if err != nil {
			return false, err
		}
		for _, task := range body.Tasks {
			for _, attempt := range task.Attempts {
				if attempt.WorkOriginID == childID {
					return true, nil
				}
			}
		}
	}
	return false, nil
}

// dagRunGuard keeps a run whose own body is not at rest (a state that is not a settled end, a held task, an open
// hold) and one that belongs to a goal that is not stopped or completed. The goal is read as it is now.
func (p *pass) dagRunGuard(job jobfiles.Job) (string, error) {
	if err := p.runsReadable(); err != nil {
		return "", err
	}
	body, err := p.readDAG(job.ID)
	if err != nil {
		return "", err
	}
	switch body.State {
	case "completed", "failed", "cancelled":
	default:
		return seam.StorageSkipRunNotTerminal, nil
	}
	for _, task := range body.Tasks {
		if task.State == "held" {
			return seam.StorageSkipHeldTask, nil
		}
	}
	for _, hold := range body.Holds {
		if hold.State == "open" {
			return seam.StorageSkipHeldTask, nil
		}
	}
	if body.GoalID == "" {
		return "", nil
	}
	goal, _, err := p.s.cfg.Jobs.ReadRetained(body.GoalID)
	switch {
	case jobfiles.IsMissing(err):
		return "", nil // the goal was deleted, so nothing is waiting on this run
	case err != nil:
		return "", fmt.Errorf("read the goal of DAG run %s: %w", job.ID, err)
	case !stoppedOrCompleted(goal.State):
		return seam.StorageSkipActiveGoal, nil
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
