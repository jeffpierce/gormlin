package exec

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// backgroundNotice tells the model, in words, what a transferred waiter means:
// the command is still running as a retained job, this turn no longer waits for
// it, its terminal result arrives later in this conversation as a job result
// naming the same job, and the move ended its time limit (from then on it runs
// like a background command until it ends or is cancelled). A command that
// ended just after the move already has its result here, and the job result
// still follows.
func backgroundNotice(job seam.JobRecord, waiter seam.JobWaiter, state seam.JobState) string {
	if waiter.State != seam.JobWaiterTransferred {
		return ""
	}
	if state == seam.JobTerminal {
		return fmt.Sprintf("This command was moved to the background and ended right after; its result is above. "+
			"The same result also arrives in this conversation as a job result for job_id %s.", job.JobID)
	}
	return fmt.Sprintf("This command was moved to the background and is still running as job %s (attempt %s). "+
		"This turn no longer waits for it; stdout and stderr above are only the output so far. "+
		"It has no time limit now: it runs until it ends or is cancelled. "+
		"When it ends, its result is delivered to this conversation as a job result for job_id %s; "+
		"read its full output then with the jobs tool, action output. "+
		"To stop it sooner, use the jobs tool, action cancel, with this job_id and job_attempt_id.",
		job.JobID, job.JobAttemptID, job.JobID)
}
