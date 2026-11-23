package storagesweep

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/jobs"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// pendingResults is the command job results still queued for delivery, asked once per pass.
func (p *pass) pendingResults() (map[string]bool, error) {
	if !p.pendingLoaded {
		p.pendingLoaded = true
		rows, err := p.s.cfg.Results.QueuedJobResults(p.ctx, 100)
		if err != nil {
			p.pendingErr = err
		} else {
			p.pending = make(map[string]bool, len(rows))
			for _, row := range rows {
				p.pending[string(row.Result.Source.JobID)] = true
			}
		}
	}
	return p.pending, p.pendingErr
}

// commandResultGuard keeps a command job that still owes its result to a parent conversation: it is in the
// delivery queue, or its own file says the delivery is not finished (jobs.ResultOwed).
func (p *pass) commandResultGuard(job jobfiles.Job) (string, error) {
	pending, err := p.pendingResults()
	if err != nil {
		return "", fmt.Errorf("cannot tell whether results are still queued for delivery: %w", err)
	}
	if pending[job.ID] {
		return seam.StorageSkipUndeliveredResult, nil
	}
	full, err := p.s.cfg.Jobs.Read(job.ID)
	if err != nil {
		return "", fmt.Errorf("read command job: %w", err)
	}
	owed, why, err := jobs.ResultOwed(full)
	if err != nil {
		return "", err
	}
	if owed {
		p.s.cfg.Log.Debug("storage sweep: command job kept, its result is still owed", "module", "storage", "job_id", job.ID, "cause", why)
		return seam.StorageSkipUndeliveredResult, nil
	}
	return "", nil
}

// dagView is what the sweep needs to know about running DAG runs and active goals, read once per pass.
type dagView struct {
	runningChildren map[string]bool // child assignments of a run that is not finished
	activeGoals     map[string]bool // goals that are not stopped or completed
}

type dagBody struct {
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
	return body, nil
}

func (p *pass) dagState() (dagView, error) {
	if p.dagLoaded {
		return p.dag, p.dagErr
	}
	p.dagLoaded = true
	view := dagView{runningChildren: map[string]bool{}, activeGoals: map[string]bool{}}
	p.dagErr = func() error {
		runs, err := p.s.cfg.Jobs.ListEnvelopes(seam.StorageKindDAG)
		if err != nil {
			return fmt.Errorf("list DAG runs: %w", err)
		}
		for _, run := range runs {
			if finished(run.State) {
				continue
			}
			body, err := p.readDAG(run.ID)
			if err != nil {
				return err
			}
			for _, task := range body.Tasks {
				for _, attempt := range task.Attempts {
					if attempt.WorkOriginID != "" {
						view.runningChildren[attempt.WorkOriginID] = true
					}
				}
			}
		}
		goals, err := p.s.cfg.Jobs.ListEnvelopes(seam.StorageKindGoal)
		if err != nil {
			return fmt.Errorf("list goals: %w", err)
		}
		for _, goal := range goals {
			if !stoppedOrCompleted(goal.State) {
				view.activeGoals[goal.ID] = true
			}
		}
		return nil
	}()
	p.dag = view
	return p.dag, p.dagErr
}

// dagRunGuard keeps a finished run that still has a held task or an open hold, or that belongs to a goal
// that is not stopped or completed.
func (p *pass) dagRunGuard(job jobfiles.Job) (string, error) {
	view, err := p.dagState()
	if err != nil {
		return "", err
	}
	body, err := p.readDAG(job.ID)
	if err != nil {
		return "", err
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
	if body.GoalID != "" && view.activeGoals[body.GoalID] {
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

// childResultGuard keeps a child assignment whose result is still owed to its parent, or whose delivery
// the conversation store cannot show (its own review of the retained assignment).
func (p *pass) childResultGuard(job jobfiles.Job) (string, error) {
	full, err := p.s.cfg.Jobs.Read(job.ID)
	if err != nil {
		return "", fmt.Errorf("read child assignment: %w", err)
	}
	review, err := p.s.cfg.Children.ArchivedJobDeliveryReview(p.ctx, full)
	if err != nil {
		return "", fmt.Errorf("check child result delivery: %w", err)
	}
	if review != "" {
		p.s.cfg.Log.Debug("storage sweep: child assignment kept, its result is still owed", "module", "storage", "job_id", job.ID, "cause", review)
		return seam.StorageSkipUndeliveredResult, nil
	}
	return "", nil
}
