package appserver

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/procspawn"
	"io"
	"log/slog"
	"syscall"
	"time"
)

const processTreeCleanupTimeout = 10 * time.Second

// CleanupUncertainError means the caller must retain any home/lease marker.
// Its text is fixed and contains no process, path, or OS error detail.
type CleanupUncertainError struct {
	cause string
	err   error
}

func (e *CleanupUncertainError) Unwrap() error { return e.err }

func (e *CleanupUncertainError) Error() string {
	if e == nil || e.cause == "" {
		return "appserver: process cleanup uncertain"
	}
	return "appserver: process cleanup uncertain: " + e.cause
}

func IsCleanupUncertain(err error) bool {
	var uncertain *CleanupUncertainError
	return errors.As(err, &uncertain)
}

type processTree interface {
	close(*procspawn.Cmd) error
	identity() ProcessIdentity
}

type processTreeError struct {
	cause string
	err   error
}

func (e *processTreeError) Unwrap() error { return e.err }

func (e *processTreeError) Error() string {
	if e == nil || e.cause == "" {
		return "appserver: process tree unavailable"
	}
	return "appserver: process tree unavailable: " + e.cause
}

func processTreeCause(err error) string {
	var treeErr *processTreeError
	if errors.As(err, &treeErr) && treeErr != nil && treeErr.cause != "" {
		return treeErr.cause
	}
	var uncertain *CleanupUncertainError
	if errors.As(err, &uncertain) && uncertain != nil && uncertain.cause != "" {
		return uncertain.cause
	}
	return "cause_not_reported"
}

func logProcessTreeDecision(pid int, phase, state, cause string) {
	slog.Info("codex app-server process tree", "module", "provider.codex.process_tree", "pid", pid, "phase", phase, "state", state, "cause", cause)
}

func logProcessTreeFailure(pid int, phase string, err error) {
	var errno syscall.Errno
	_ = errors.As(err, &errno)
	var rpc rpcError
	_ = errors.As(err, &rpc)
	slog.Warn("codex app-server process tree", "module", "provider.codex.process_tree", "pid", pid,
		"phase", phase, "state", "failed", "effect", "child process cleanup may be incomplete", "cause_type", processTreeCause(err), "errno", int(errno), "rpc_code", rpc.Code)
}

func newCleanupUncertainError(pid int, phase, cause string) error {
	err := &CleanupUncertainError{cause: cause}
	logProcessTreeFailure(pid, phase, err)
	return err
}

func cleanupStartedProcess(cmd *procspawn.Cmd, cancel context.CancelFunc, pipes ...io.Closer) error {
	for _, pipe := range pipes {
		if pipe != nil {
			_ = pipe.Close()
		}
	}
	if cancel != nil {
		cancel()
	}
	if cmd == nil || cmd.Process == nil {
		return nil
	}
	wait := make(chan error, 1)
	go func() { wait <- cmd.Wait() }()
	timer := time.NewTimer(processTreeCleanupTimeout)
	defer timer.Stop()
	select {
	case <-wait:
		return nil
	case <-timer.C:
		pid := 0
		if cmd.Process != nil {
			pid = cmd.Process.Pid
		}
		return newCleanupUncertainError(pid, "startup_cleanup", "startup_cleanup_timeout")
	}
}
