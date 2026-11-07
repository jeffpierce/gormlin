package managedprocess

import (
	"context"
	"errors"
	"regexp"
	"strings"
	"sync"

	"github.com/jeffpierce/gormlin/internal/jobprocess"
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
		fixed, err := l.Snapshot()
		if err != nil {
			return "", "binary_unavailable"
		}
		return fixed.ObserveVersion(ctx)
	}
	var mu sync.Mutex
	var output []byte
	truncated := false
	process, err := jobprocess.NewWithOptions(l.log, jobprocess.Options{GuardLogPath: l.guardLogPath}).Start(ctx, seam.JobProcessSpec{
		Executable: l.binary, Args: []string{"--version"}, Env: append([]string(nil), l.env...),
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
	if process != nil {
		defer process.Close()
	}
	if err != nil {
		return "", "version_process_start_failed"
	}
	// Start's context does not terminate a contained process. Owner cancellation
	// therefore closes its exact handle, including descendants and pipe readers.
	stop := context.AfterFunc(ctx, func() { _ = process.Close() })
	defer stop()
	exit, err := process.Wait(ctx)
	if errors.Is(ctx.Err(), context.DeadlineExceeded) {
		return "", "version_observation_timeout"
	}
	if ctx.Err() != nil {
		return "", "version_observation_cancelled"
	}
	if err != nil || !exit.RootExited || !exit.GroupEmpty || !exit.OutputDrainComplete {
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
