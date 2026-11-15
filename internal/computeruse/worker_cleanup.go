package computeruse

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const workerCleanupProofWait = 1200 * time.Millisecond

// retryPendingRuns performs one bounded retry for a retained run. Unresolved
// ownership remains reachable in active for a later explicit retry.
func (b *workerBackend) retryPendingRuns() error {
	b.mu.Lock()
	var pending *workerRun
	for run := range b.active {
		run.mu.Lock()
		isPending := run.cleanupPending && !run.executing
		run.mu.Unlock()
		if isPending {
			pending = run
			break
		}
	}
	b.mu.Unlock()
	if pending == nil {
		return nil
	}
	_, err, settled := b.settleWorkerRun(pending, true)
	if settled {
		b.removeSettledRun(pending)
		return nil
	}
	return err
}

// settleWorkerRun records cleanup intent before Close and retains both the
// process and request path until Close and exact group-exit proof succeed.
func (b *workerBackend) settleWorkerRun(run *workerRun, terminate bool) (seam.JobProcessExit, error, bool) {
	run.mu.Lock()
	defer run.mu.Unlock()
	if run.starting {
		run.cleanupIntent = true
		run.cleanupPending = true
		run.cleanupAttempted = true
		run.cleanupError = errors.New("computer helper process start outcome remains pending")
		return seam.JobProcessExit{}, run.cleanupError, false
	}
	run.cleanupIntent = true
	process, requestPath := run.process, run.requestPath
	var cleanupExit seam.JobProcessExit
	var errs []error
	settled := process == nil
	cleanupReason := ""
	if process != nil {
		var terminateErr error
		if terminate {
			ctx, cancel := context.WithTimeout(context.Background(), workerCleanupProofWait)
			terminateErr = process.Terminate(ctx)
			cancel()
		}
		closeErr := process.Close()
		ctx, cancel := context.WithTimeout(context.Background(), workerCleanupProofWait)
		var observeErr error
		cleanupExit, observeErr = seam.ObserveJobCleanup(ctx, process)
		cancel()
		settled = closeErr == nil && observeErr == nil && cleanupExit.RootExited && cleanupExit.GroupEmpty
		if settled {
			run.process = nil
		} else {
			if terminateErr != nil {
				errs = append(errs, terminateErr)
			}
			if closeErr != nil {
				errs = append(errs, closeErr)
			}
			if observeErr != nil {
				errs = append(errs, observeErr)
			}
			if !cleanupExit.RootExited || !cleanupExit.GroupEmpty {
				errs = append(errs, errors.New("computer helper process group remains unconfirmed"))
			}
			cleanupReason = "worker_cleanup_unresolved"
			if closeErr != nil {
				cleanupReason = "worker_handle_close_failed"
			} else if observeErr != nil {
				cleanupReason = "worker_cleanup_observation_failed"
			}
		}
	}
	if settled && requestPath != "" {
		if err := os.Remove(requestPath); err != nil && !errors.Is(err, os.ErrNotExist) {
			errs = append(errs, errors.New("computer helper request file removal failed"))
			cleanupReason = "worker_request_file_removal_failed"
			settled = false
		} else {
			run.requestPath = ""
		}
	}
	if !settled && len(errs) == 0 {
		errs = append(errs, errors.New("computer helper cleanup remains unconfirmed"))
		cleanupReason = "worker_cleanup_unresolved"
	}
	run.cleanupPending = !settled
	cleanupErr := errors.Join(errs...)
	run.cleanupAttempted = true
	run.cleanupError = cleanupErr
	if !settled {
		attrs := []any{"module", "computer", "cause_type", cleanupReason, "cleanup_error", cleanupErr,
			"request_path_retained", run.requestPath != ""}
		if process != nil {
			identity := process.Identity()
			attrs = append(attrs, "pid", identity.PID, "creation_token", identity.CreationToken)
		}
		b.log.Warn("computer helper cleanup remains unconfirmed", attrs...)
	}
	return cleanupExit, cleanupErr, settled
}

func (b *workerBackend) removeSettledRun(run *workerRun) {
	run.mu.Lock()
	pending := run.cleanupPending || run.process != nil || run.requestPath != "" || run.starting
	run.mu.Unlock()
	if pending {
		return
	}
	b.mu.Lock()
	delete(b.active, run)
	b.mu.Unlock()
}
