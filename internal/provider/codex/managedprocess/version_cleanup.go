package managedprocess

import (
	"context"
	"errors"
	"log/slog"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const versionCleanupWait = time.Second

// versionProbeOwner is shared by launcher snapshots so an unresolved probe
// stays owned when binary resolution creates a fresh immutable launcher.
type versionProbeOwner struct {
	mu        sync.Mutex
	pending   seam.JobProcess
	lastError error
}

// settleVersionProcess records cleanup intent before Close. The returned
// observation is cleanup-only and never replaces the probe's saved Wait facts.
func (l *Launcher) settleVersionProcess(process seam.JobProcess, terminate bool) (seam.JobProcessExit, error, bool) {
	if process == nil {
		return seam.JobProcessExit{}, nil, true
	}
	owner := l.versionOwner
	if owner == nil {
		owner = &versionProbeOwner{}
		l.versionOwner = owner
	}
	owner.pending = process
	var terminateErr error
	if terminate {
		ctx, cancel := context.WithTimeout(context.Background(), versionCleanupWait)
		terminateErr = process.Terminate(ctx)
		cancel()
	}
	closeErr := process.Close()
	ctx, cancel := context.WithTimeout(context.Background(), versionCleanupWait)
	exit, observeErr := seam.ObserveJobCleanup(ctx, process)
	cancel()
	proof := closeErr == nil && observeErr == nil && exit.RootExited && exit.GroupEmpty
	if proof {
		owner.pending = nil
		owner.lastError = errors.Join(terminateErr, closeErr, observeErr)
		return exit, owner.lastError, true
	}
	var errs []error
	if terminateErr != nil {
		errs = append(errs, terminateErr)
	}
	if closeErr != nil {
		errs = append(errs, closeErr)
	}
	if observeErr != nil {
		errs = append(errs, observeErr)
	}
	if !exit.RootExited || !exit.GroupEmpty {
		errs = append(errs, errors.New("owned version probe cleanup remains unconfirmed"))
	}
	owner.lastError = errors.Join(errs...)
	log := l.log
	if log == nil {
		log = slog.Default()
	}
	identity := process.Identity()
	log.Warn("managed Codex version probe cleanup remains unconfirmed", "module", "provider.codex.managed",
		"cause_type", "version_cleanup_unconfirmed", "pid", identity.PID,
		"creation_token", identity.CreationToken, "cleanup_error", owner.lastError)
	return exit, owner.lastError, false
}

func (l *Launcher) retryVersionCleanup() bool {
	owner := l.versionOwner
	if owner == nil || owner.pending == nil {
		return true
	}
	_, _, settled := l.settleVersionProcess(owner.pending, true)
	return settled
}
