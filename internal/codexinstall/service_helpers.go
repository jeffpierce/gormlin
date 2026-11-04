package codexinstall

import (
	"errors"
	"fmt"
	"strings"
	"syscall"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func applyDiscovery(out *seam.CodexInstallObservation, result discoveryResult) {
	out.CodexFound = cloneBool(result.found)
	out.CodexPath = result.path
	out.DiscoveryCause = result.cause
}

func (s *Service) setExit(op *operation, code int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	op.observation.ExitCode = &code
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
}

func (s *Service) recordTerminationFailure(op *operation, err error) {
	if err == nil {
		return
	}
	s.recordCause(op, seam.CodexInstallCauseTerminationFailed, safeProcessError(err))
}

func (s *Service) recordCause(op *operation, cause seam.CodexInstallCause, detail string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op.terminationErr == "" {
		op.terminationErr = detail
		op.observation.TerminationError = detail
	}
	if op.observation.CauseType == "" {
		op.observation.CauseType = cause
	}
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
}

func (s *Service) recordWaitFailure(op *operation, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op.observation.ProcessError == "" {
		op.observation.ProcessError = safeProcessError(err)
	}
	if op.observation.CauseType == "" {
		op.observation.CauseType = seam.CodexInstallCauseWaitFailed
	}
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
}

func (s *Service) recordStartFailure(op *operation, err error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if op.observation.ProcessError == "" {
		op.observation.ProcessError = safeProcessError(err)
	}
	op.observation.CauseType = seam.CodexInstallCauseLaunchFailed
	op.observation.ObservedAt = nowText()
	s.last = cloneObservation(op.observation)
	s.changed()
}

func (s *Service) snapshot(op *operation) seam.CodexInstallObservation {
	s.mu.Lock()
	defer s.mu.Unlock()
	return cloneObservation(op.observation)
}

func causeForPlan(err error) seam.CodexInstallCause {
	if errors.Is(err, errUnsupportedOS) {
		return seam.CodexInstallCauseUnsupportedOS
	}
	return seam.CodexInstallCauseUnavailable
}

func safeProcessError(err error) string {
	if err == nil {
		return ""
	}
	stage := "process"
	var staged interface{ ProcessFailureStage() string }
	if errors.As(err, &staged) && staged.ProcessFailureStage() != "" {
		stage = staged.ProcessFailureStage()
	}
	var number syscall.Errno
	if errors.As(err, &number) {
		return fmt.Sprintf("stage=%s os_error=%d", stage, uint64(number))
	}
	return "stage=" + strings.ReplaceAll(stage, " ", "_")
}

func installError(cause seam.CodexInstallCause, err error) error {
	return seam.CodexInstallError{Cause: cause, Err: err}
}

func cloneBool(in *bool) *bool {
	if in == nil {
		return nil
	}
	out := *in
	return &out
}

func cloneObservation(in seam.CodexInstallObservation) seam.CodexInstallObservation {
	out := in
	if in.ExitCode != nil {
		v := *in.ExitCode
		out.ExitCode = &v
	}
	if in.DurationMS != nil {
		v := *in.DurationMS
		out.DurationMS = &v
	}
	out.CodexFound = cloneBool(in.CodexFound)
	return out
}

func nowText() string { return time.Now().UTC().Format(time.RFC3339Nano) }

var _ seam.CodexInstaller = (*Service)(nil)
