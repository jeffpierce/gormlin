package conversation

import (
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// projectRosterJob sets a row from the child's assignment job, the one durable
// record of how a child ended. In-process invocations, results and dispatch
// intents end with the host, so a child of an earlier run is read from here;
// boot has already turned a job left running or held into interrupted. The
// envelope is the one this page's scan saw when it has it, else the job file.
func (s *Store) projectRosterJob(row *seam.WorkerRosterRow, scanned map[seam.OpaqueID]jobfiles.Job, trace *rosterTrace) error {
	job, seen := scanned[row.WorkOriginID]
	if !seen {
		var err error
		if job, err = s.homes.Jobs.Read(string(row.WorkOriginID)); err != nil {
			return err
		}
		if trace != nil {
			trace.opened++
		}
	}
	switch job.State {
	case jobfiles.StateDone:
		row.State = seam.WorkerRosterCompleted
	case jobfiles.StateFailed:
		row.State = seam.WorkerRosterFailed
	case jobfiles.StateCancelled:
		row.State = seam.WorkerRosterCancelled
	case jobfiles.StateHeld:
		row.State = seam.WorkerRosterHeld
	case jobfiles.StateInterrupted:
		row.State = seam.WorkerRosterInterrupted
	case jobfiles.StateRunning:
		row.State = seam.WorkerRosterRunning
	}
	row.Reason = "assignment_job_" + job.State
	if job.Cause != "" {
		row.Reason += ": " + job.Cause
	}
	if job.State != jobfiles.StateRunning {
		finished := job.UpdatedAt
		row.FinishedAt = &finished
	}
	return nil
}
