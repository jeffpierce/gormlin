package dag

import (
	"context"
	"errors"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// controlFenceBusyWait bounds how long a Stop or Cancel fence save waits out
// another job's file write. A generic job write holds the jobs-home lock
// through its file write and sync (tens of ms); the pinned run writer only
// try-locks it and answers ErrFinalizationBusy without touching the file. The
// stop the fence records was usually the cause: the killed child's job file is
// written at the same moment (gormlin_bugs:282).
var controlFenceBusyWait = 2 * time.Second

// pinnedRunWrite is writePinnedRunAttempt; a test replaces it to refuse busy.
var pinnedRunWrite = writePinnedRunAttempt

// fenceWait marks an exact run write as a human control's fence, which waits
// for the jobs-home lock instead of failing on it.
type fenceWait struct {
	action    string
	commandID seam.OpaqueID
}

func controlFence(cmd seam.DAGTaskCommand) *fenceWait {
	return &fenceWait{action: string(cmd.Action), commandID: cmd.CommandID}
}

// writeFenceAttempt runs the pinned run write and, for a control fence, retries
// it while the writer was refused busy before it was entered. A busy refusal
// never consumes the pin or changes the file, so the retry is the same attempt.
func (s *Store) writeFenceAttempt(ctx context.Context, write *runWriteAttempt, wait *fenceWait, notices *[]func()) (matched, entered bool, err error) {
	matched, entered, err = pinnedRunWrite(ctx, write)
	if wait == nil || entered || !errors.Is(err, jobfiles.ErrFinalizationBusy) {
		return matched, entered, err
	}
	started := time.Now()
	retries := 0
	for !entered && errors.Is(err, jobfiles.ErrFinalizationBusy) && time.Since(started) < controlFenceBusyWait {
		time.Sleep(time.Millisecond)
		retries++
		matched, entered, err = pinnedRunWrite(ctx, write)
	}
	waited := time.Since(started).Milliseconds()
	outcome := "saved"
	switch {
	case matched:
	case !entered && errors.Is(err, jobfiles.ErrFinalizationBusy):
		outcome = "still_busy"
	case !entered:
		outcome = "refused"
	default:
		outcome = "unconfirmed"
	}
	runID, cause := write.expected.ID, ""
	if err != nil {
		cause = diagnosticCause(err)
	}
	*notices = append(*notices, func() {
		s.log.Info("DAG control fence waited for another job write", "module", "dag", "receipt", true, "run_id", runID,
			"action", wait.action, "command_id", wait.commandID, "waited_ms", waited, "retries", retries, "outcome", outcome, "cause", cause,
			"blocked_by", "a job file write holding the jobs-home lock (its 'jobs home lock held' line names the site)",
			"effect", "the live work was already asked to stop; the fence save waited for that write instead of failing as busy")
	})
	return matched, entered, err
}
