package codexinstall

import (
	"context"
	"errors"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const installCleanupWait = time.Second

func (s *Service) observeProcess(op *operation, proc seam.JobProcess, terminate bool) {
	var exit seam.JobProcessExit
	var waitErr error
	if terminate {
		ctx, cancel := context.WithTimeout(context.Background(), installCleanupWait)
		exit, waitErr = proc.Wait(ctx)
		cancel()
	} else {
		exit, waitErr = proc.Wait(op.ctx)
	}
	if waitErr != nil {
		s.recordWaitFailure(op, waitErr)
	}
	if waitErr == nil && exit.RootExited && exit.RootExitCode != nil {
		s.setExit(op, *exit.RootExitCode)
	}
	cleanupErr := s.retryCleanup(op, terminate || waitErr != nil || !exit.RootExited || !exit.GroupEmpty)
	discovery := discoveryResult{}
	if cleanupErr == nil {
		discovery = s.discover(s.ctx)
	}
	s.finish(op, waitErr, exit, discovery)
}

// retryCleanup owns exactly one explicit, bounded cleanup attempt. A pending
// process handle and installer script remain reachable from current until both
// group exit and successful handle close are observed.
func (s *Service) retryCleanup(op *operation, terminate bool) error {
	op.mu.Lock()
	defer op.mu.Unlock()

	s.mu.Lock()
	proc, tempFile, starting := op.process, op.tempFile, op.starting
	if proc != nil {
		op.cleanupIntent = true
	}
	s.mu.Unlock()
	var cleanupErr error
	cleanupReason := ""
	settled := proc == nil
	if proc != nil {
		var terminateErr error
		if terminate {
			ctx, cancel := context.WithTimeout(context.Background(), installCleanupWait)
			terminateErr = proc.Terminate(ctx)
			cancel()
		}
		closeErr := proc.Close()
		ctx, cancel := context.WithTimeout(context.Background(), installCleanupWait)
		cleanupExit, observeErr := seam.ObserveJobCleanup(ctx, proc)
		cancel()
		if cleanupExit.RootExited && cleanupExit.RootExitCode != nil {
			s.mu.Lock()
			if op.observation.ExitCode == nil {
				code := *cleanupExit.RootExitCode
				op.observation.ExitCode = &code
				op.observation.ObservedAt = nowText()
				s.last = cloneObservation(op.observation)
				s.changed()
			}
			s.mu.Unlock()
		}
		settled = closeErr == nil && observeErr == nil && cleanupExit.RootExited && cleanupExit.GroupEmpty
		s.mu.Lock()
		op.cleanupRootExited = closeErr == nil && observeErr == nil && cleanupExit.RootExited
		op.cleanupGroupEmpty = closeErr == nil && observeErr == nil && cleanupExit.GroupEmpty
		s.mu.Unlock()
		if !settled {
			cleanupErr = errors.Join(terminateErr, closeErr, observeErr)
			cleanupReason = "process_group_unconfirmed"
			if closeErr != nil {
				cleanupReason = "process_handle_close_failed"
			} else if observeErr != nil {
				cleanupReason = "process_cleanup_observation_failed"
			}
			if !cleanupExit.RootExited || !cleanupExit.GroupEmpty {
				cleanupErr = errors.Join(cleanupErr, errors.New("owned installer process group remains unconfirmed"))
			}
			if cleanupErr == nil {
				cleanupErr = errors.New("owned installer cleanup remains unconfirmed")
			}
		} else {
			s.mu.Lock()
			if op.process == proc {
				op.process = nil
			}
			s.mu.Unlock()
		}
	}
	if settled && !starting && tempFile != "" {
		if err := os.Remove(tempFile); err != nil && !errors.Is(err, os.ErrNotExist) {
			cleanupErr = errors.Join(cleanupErr, errors.New("installer temporary script removal failed"))
			cleanupReason = "installer_script_removal_failed"
		} else {
			s.mu.Lock()
			if op.tempFile == tempFile {
				op.tempFile = ""
			}
			s.mu.Unlock()
		}
	}
	if starting {
		cleanupErr = errors.Join(cleanupErr, errors.New("installer process start outcome remains pending"))
		cleanupReason = "process_start_outcome_pending"
	}

	s.mu.Lock()
	op.cleanupPending = op.process != nil || op.tempFile != "" || starting
	pending := op.cleanupPending
	resourceRetained := proc != nil || op.tempFile != ""
	var identity seam.HostProcessIdentity
	if op.cleanupPending {
		if cleanupErr == nil {
			cleanupErr = errors.New("owned installer cleanup remains unconfirmed")
		}
		if cleanupReason == "" {
			cleanupReason = "process_cleanup_unconfirmed"
		}
		op.terminationErr = cleanupReason
		op.observation.TerminationError = op.terminationErr
		op.observation.CauseType = seam.CodexInstallCauseTerminationFailed
		op.observation.ObservedAt = nowText()
		s.last = cloneObservation(op.observation)
		s.changed()
	}
	s.mu.Unlock()
	if pending {
		if proc != nil {
			identity = proc.Identity()
		}
		s.log.Warn("Codex install cleanup remains unconfirmed", "module", "codexinstall", "command_id", op.commandID,
			"cause_type", cleanupReason, "pid", identity.PID, "creation_token", identity.CreationToken,
			"resource_retained", resourceRetained)
		return cleanupErr
	}
	return nil
}
