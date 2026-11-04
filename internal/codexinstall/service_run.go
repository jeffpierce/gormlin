package codexinstall

import (
	"context"
	"os"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type discoveryResult struct {
	found *bool
	path  string
	cause seam.CredentialDiscoveryCause
}

func (s *Service) prepareAndLaunch(op *operation) {
	discovery := s.discover(op.ctx)
	s.mu.Lock()
	applyDiscovery(&op.observation, discovery)
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
	if op.cancelRequested || s.closed || op.ctx.Err() != nil {
		s.finishBeforeStartLocked(op)
		s.mu.Unlock()
		return
	}
	if discovery.found != nil && *discovery.found {
		op.observation.State = seam.CodexInstallAlreadyPresent
		op.observation.ObservedAt = nowText()
		s.last = cloneObservation(op.observation)
		s.changed()
		op.cancel()
		close(op.done)
		s.mu.Unlock()
		return
	}
	s.mu.Unlock()
	_, _ = s.launch(op.ctx, op)
}

func (s *Service) finishBeforeStartLocked(op *operation) {
	op.observation.State = seam.CodexInstallCancelled
	if op.shutdown {
		op.observation.CauseType = seam.CodexInstallCauseShutdown
	} else {
		op.observation.CauseType = seam.CodexInstallCauseCancelled
	}
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
	op.cancel()
	close(op.done)
}

func (s *Service) launch(ctx context.Context, op *operation) (seam.CodexInstallObservation, error) {
	spec, tempFile, err := s.plan(op.commandID)
	if err != nil {
		s.finishWithoutProcess(op, causeForPlan(err), nil)
		return s.snapshot(op), nil
	}
	op.tempFile = tempFile
	if ctx.Err() != nil {
		s.mu.Lock()
		s.finishBeforeStartLocked(op)
		s.mu.Unlock()
		return s.snapshot(op), nil
	}
	proc, startErr := s.launcher.Start(ctx, spec, func(seam.JobOutputSource, []byte) {})
	if proc == nil {
		s.finishWithoutProcess(op, seam.CodexInstallCauseLaunchFailed, startErr)
		return s.snapshot(op), nil
	}
	s.mu.Lock()
	op.process = proc
	op.started = time.Now()
	op.observation.StartedAt = nowText()
	if startErr != nil {
		op.startCause = seam.CodexInstallCauseLaunchFailed
	}
	terminate := op.cancelRequested || s.closed || startErr != nil
	if terminal(op.observation.State) {
		terminate = true
	} else if terminate {
		op.observation.State = seam.CodexInstallCancelling
	} else {
		op.observation.State = seam.CodexInstallRunning
	}
	op.observation.StartedAt = nowText()
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
	s.mu.Unlock()
	if startErr != nil {
		s.recordStartFailure(op, startErr)
	}
	if terminate {
		if err := proc.Terminate(context.Background()); err != nil {
			s.recordTerminationFailure(op, err)
		}
	}
	go s.observeProcess(op, proc)
	return s.snapshot(op), nil
}

func (s *Service) observeProcess(op *operation, proc seam.JobProcess) {
	exit, waitErr := proc.Wait(context.Background())
	if waitErr != nil {
		s.recordWaitFailure(op, waitErr)
		_ = proc.Close()
		exit, waitErr = proc.Wait(context.Background())
	}
	closeErr := proc.Close()
	if waitErr == nil && exit.RootExited {
		code := exit.RootExitCode
		if code != nil {
			copyCode := *code
			s.setExit(op, copyCode)
		}
	}
	if closeErr != nil {
		s.recordTerminationFailure(op, closeErr)
	}
	discovery := s.discover(s.ctx)
	s.finish(op, waitErr, exit, discovery)
	if op.tempFile != "" {
		_ = os.Remove(op.tempFile)
	}
}

func (s *Service) finish(op *operation, waitErr error, exit seam.JobProcessExit, discovery discoveryResult) {
	s.mu.Lock()
	defer s.mu.Unlock()
	applyDiscovery(&op.observation, discovery)
	if waitErr != nil || !exit.RootExited || !exit.GroupEmpty {
		op.observation.State = seam.CodexInstallFailed
		if op.observation.CauseType == "" {
			op.observation.CauseType = seam.CodexInstallCauseWaitFailed
		}
	} else if op.startCause != "" {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = op.startCause
	} else if exit.RootExitCode == nil {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = seam.CodexInstallCauseWaitFailed
	} else if op.cancelRequested {
		op.observation.State = seam.CodexInstallCancelled
		if op.shutdown {
			op.observation.CauseType = seam.CodexInstallCauseShutdown
		} else if op.terminationErr == "" {
			op.observation.CauseType = seam.CodexInstallCauseCancelled
		}
	} else if *exit.RootExitCode != 0 {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = seam.CodexInstallCauseExitNonzero
	} else if discovery.found == nil {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = seam.CodexInstallCauseDiscoveryUnavailable
	} else if !*discovery.found {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = seam.CodexInstallCauseExecutableNotObserved
	} else {
		op.observation.State = seam.CodexInstallDone
		op.observation.CauseType = ""
	}
	if !op.started.IsZero() {
		duration := time.Since(op.started).Milliseconds()
		op.observation.DurationMS = &duration
	}
	op.observation.ObservedAt = nowText()
	if op.terminationErr != "" {
		op.observation.TerminationError = op.terminationErr
	}
	s.last = cloneObservation(op.observation)
	s.changed()
	op.cancel()
	close(op.done)
	s.log.Info("codex install observed", "module", "codexinstall", "command_id", op.commandID,
		"state", op.observation.State, "cause_type", op.observation.CauseType,
		"exit_code", op.observation.ExitCode, "codex_found", op.observation.CodexFound,
		"codex_path", op.observation.CodexPath, "duration_ms", op.observation.DurationMS)
}

func (s *Service) finishWithoutProcess(op *operation, cause seam.CodexInstallCause, processErr error) {
	discovery := s.discover(op.ctx)
	s.mu.Lock()
	if op.cancelRequested || s.closed {
		op.observation.State = seam.CodexInstallCancelled
		if op.shutdown {
			op.observation.CauseType = seam.CodexInstallCauseShutdown
		} else {
			op.observation.CauseType = seam.CodexInstallCauseCancelled
		}
	} else {
		op.observation.State = seam.CodexInstallFailed
		op.observation.CauseType = cause
	}
	if processErr != nil {
		op.observation.ProcessError = safeProcessError(processErr)
	}
	applyDiscovery(&op.observation, discovery)
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
	op.cancel()
	close(op.done)
	s.mu.Unlock()
	s.log.Warn("codex install did not start", "module", "codexinstall", "command_id", op.commandID,
		"cause_type", cause, "effect", "codex install not started", "codex_found", op.observation.CodexFound, "codex_path", op.observation.CodexPath)
}

func (s *Service) discover(ctx context.Context) discoveryResult {
	if s.discovery == nil {
		return discoveryResult{cause: seam.CredentialCauseObservationUnavailable}
	}
	snapshot, err := s.discovery.Discover(ctx, seam.CredentialDiscoveryRequest{})
	if err != nil {
		return discoveryResult{cause: seam.CredentialCauseObservationUnavailable}
	}
	for _, row := range snapshot.Sources {
		if row.Provider != seam.CredentialSourceProviderCodex || row.Kind != seam.CredentialSourceKindCodexExecutable {
			continue
		}
		switch row.State {
		case seam.CredentialSourceFound:
			found := true
			return discoveryResult{found: &found, path: row.Endpoint}
		case seam.CredentialSourceAbsent:
			found := false
			return discoveryResult{found: &found}
		default:
			return discoveryResult{cause: row.CauseType}
		}
	}
	return discoveryResult{cause: seam.CredentialCauseObservationUnavailable}
}
