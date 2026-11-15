package managedprocess

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
	"github.com/jeffpierce/gormlin/internal/provider/codex/launchspec"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var codexVersionLine = regexp.MustCompile(`^codex(?:-cli)?[ \t]+([0-9]+(?:\.[0-9]+){1,3}(?:[-+][0-9A-Za-z.-]+)?)[ \t]*$`)

// ObserveVersion runs only --version on this exact executable with its filtered
// environment. It selects no home or credential, starts no app-server/login,
// and returns only the closed version grammar, never arbitrary command output.
// It has the owning caller's lifetime; diagnostics need not wait for it.
func (l *Launcher) ObserveVersion(ctx context.Context) (string, string) {
	if l == nil || ctx == nil || ctx.Err() != nil {
		return "", "version_observation_cancelled"
	}
	if l.resolveBinary != nil {
		owner := l.ensureVersionOwner()
		owner.mu.Lock()
		settled := l.retryVersionCleanup()
		owner.mu.Unlock()
		if !settled {
			return "", "version_cleanup_unconfirmed"
		}
		fixed, err := l.Snapshot()
		if err != nil {
			return "", "binary_unavailable"
		}
		return fixed.ObserveVersion(ctx)
	}
	owner := l.ensureVersionOwner()
	owner.mu.Lock()
	defer owner.mu.Unlock()
	if !l.retryVersionCleanup() {
		return "", "version_cleanup_unconfirmed"
	}
	var mu sync.Mutex
	var output []byte
	truncated := false
	process, err := jobprocess.NewWithOptions(l.log, jobprocess.Options{GuardLogPath: l.guardLogPath}).Start(ctx, seam.JobProcessSpec{
		Executable: l.launchBinary, Args: launchspec.Args(l.launchPrefix, "--version"), Env: append([]string(nil), l.env...),
	}, func(source seam.JobOutputSource, chunk []byte) {
		if source != seam.JobStdout {
			return
		}
		mu.Lock()
		defer mu.Unlock()
		remaining := 4096 - len(output)
		if len(chunk) > remaining {
			chunk = chunk[:remaining]
			truncated = true
		}
		output = append(output, chunk...)
	})
	if process == nil {
		return "", "version_process_start_failed"
	}
	if err != nil {
		_, _, settled := l.settleVersionProcess(process, true)
		if !settled {
			return "", "version_cleanup_unconfirmed"
		}
		return "", "version_process_start_failed"
	}
	exit, waitErr := process.Wait(ctx)
	if waitErr != nil || ctx.Err() != nil {
		_, _, settled := l.settleVersionProcess(process, true)
		if !settled {
			return "", "version_cleanup_unconfirmed"
		}
		if errors.Is(ctx.Err(), context.DeadlineExceeded) {
			return "", "version_observation_timeout"
		}
		if ctx.Err() != nil {
			return "", "version_observation_cancelled"
		}
		return "", "version_process_exit_unobserved"
	}
	_, _, settled := l.settleVersionProcess(process, !exit.RootExited || !exit.GroupEmpty)
	if !settled {
		return "", "version_cleanup_unconfirmed"
	}
	if !exit.RootExited || !exit.GroupEmpty || !exit.OutputDrainComplete {
		return "", "version_process_exit_unobserved"
	}
	if exit.RootExitCode == nil || *exit.RootExitCode != 0 {
		return "", "version_process_nonzero_exit"
	}
	mu.Lock()
	defer mu.Unlock()
	if truncated {
		return "", "version_output_truncated"
	}
	match := codexVersionLine.FindStringSubmatch(strings.TrimSpace(string(output)))
	if match == nil {
		return "", "version_output_unrecognized"
	}
	return match[1], ""
}
