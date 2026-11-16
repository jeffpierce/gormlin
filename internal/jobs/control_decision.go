package jobs

import "github.com/jeffpierce/gormlin/internal/seam"

// decidedFirst names the decision a control found already recorded on a job:
// its end, the move of its waiter to the background, host shutdown, its time
// limit, its turn being stopped, or a cancel. Empty means nothing has decided
// it. Every control reads it under the job's one writer, so the name is the
// decision that won, never a guess from a later moment.
func decidedFirst(job seam.JobRecord, waiter *seam.JobWaiter) seam.JobFenceRefusal {
	switch {
	case job.State == seam.JobTerminal || (waiter != nil && waiter.State == seam.JobWaiterTerminal):
		return seam.JobFenceRefusedEnded
	case waiter != nil && waiter.State == seam.JobWaiterTransferred:
		return seam.JobFenceRefusedMoved
	case job.ShutdownRequested:
		return seam.JobFenceRefusedShutdown
	case job.CancelRequested && waiter != nil && waiter.FenceReason == seam.JobFenceExecutionDeadline:
		return seam.JobFenceRefusedDeadline
	case job.CancelRequested && waiter != nil && waiter.FenceReason == seam.JobFenceParentCancelled:
		return seam.JobFenceRefusedParent
	case job.CancelRequested:
		return seam.JobFenceRefusedCancel
	}
	return ""
}
