package jobs

import (
	"fmt"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// ResultOwed says whether a finished command job still owes its result to a parent conversation, and
// why. The storage sweep asks it before it moves a job out of the hot directory (gormlin_bugs:196).
//
// A foreground command that ended while its caller waited delivered its result in line: its waiter is
// terminal and was never transferred, and it owes nothing. A job whose waiter was transferred to the
// parent (detached) owes a wake: until the delivery is recorded as enrolled in the parent's inbox it is
// owed, and a held delivery is still owed. A job with a delivery but no waiter, or a waiter that has not
// settled, cannot be shown to owe nothing and is reported as owed. DeleteResultToPreserve answers a
// different question (what must survive a delete) and refuses every in-line foreground job.
func ResultOwed(job jobfiles.Job) (owed bool, why string, err error) {
	b, err := decodeBody(job, seam.JobTarget{})
	if err != nil {
		return false, "", fmt.Errorf("read command job %s: %w", job.ID, err)
	}
	if d := b.Delivery; d != nil {
		if d.State == seam.JobResultEnrolled {
			return false, "", nil
		}
		return true, "result delivery is " + string(d.State), nil
	}
	w := b.Waiter
	switch {
	case w == nil:
		return false, "", nil
	case w.TransferCommandID != "":
		return true, "transferred to its parent and no delivery is recorded yet", nil
	case w.State != seam.JobWaiterTerminal:
		return true, "its waiter is " + string(w.State), nil
	}
	return false, "", nil
}
