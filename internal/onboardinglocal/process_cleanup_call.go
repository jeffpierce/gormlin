package onboardinglocal

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type ownedProcessCleanupResult struct {
	terminateErr   error
	closeErr       error
	observeErr     error
	exit           seam.JobProcessExit
	panicked       bool
	phase          string
	closeSucceeded bool
}

// A handle-method panic leaves its effect unknown. Do not call subsequent
// methods here; the original handle and completed-unconfirmed task stay owned.
func callOwnedProcessCleanup(process seam.JobProcess, terminate bool) (result ownedProcessCleanupResult) {
	defer func() {
		if recover() != nil {
			result.panicked = true
		}
	}()
	if terminate {
		result.phase = "terminate"
		ctx, cancel := context.WithTimeout(context.Background(), ownedCleanupWait)
		defer cancel()
		result.terminateErr = process.Terminate(ctx)
	}
	result.phase = "close"
	result.closeErr = process.Close()
	result.closeSucceeded = result.closeErr == nil
	result.phase = "observe"
	ctx, cancel := context.WithTimeout(context.Background(), ownedCleanupWait)
	defer cancel()
	result.exit, result.observeErr = seam.ObserveJobCleanup(ctx, process)
	result.phase = "complete"
	return result
}
