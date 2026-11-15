//go:build darwin

package claudecode

import (
	"context"
	"errors"
	"fmt"
	"os/exec"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/signinterminal"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// LaunchTerminal writes the operator-owned login command and opens it in Terminal.
// The visible shell owns the interactive flow; Gormlin only observes LaunchServices.
func LaunchTerminal(ctx context.Context, executable string, args []string) error {
	if ctx == nil {
		ctx = context.Background()
	}
	script, err := signInScript(executable, args)
	if err != nil {
		return refuse("signin-launch", pathRefusalCause(), DetailPathNotLaunchable, err)
	}
	path, err := signinterminal.Script(string(script))
	if err != nil {
		return refuse("signin-launch", launchFailureCause(ctx, err), DetailTerminalOpenFailed, err)
	}
	first := runOpen(ctx, path)
	if first == nil {
		return nil
	}
	second := runOpen(ctx, "-a", "Terminal", path)
	if second == nil {
		return nil
	}
	signinterminal.Remove(path)
	return refuse("signin-launch", launchFailureCause(ctx, second), DetailTerminalOpenFailed,
		fmt.Errorf("open failed (%v); Terminal fallback failed (%w)", first, second))
}

func runOpen(ctx context.Context, args ...string) error {
	command := procspawn.CommandContext(ctx, "/usr/bin/open", args...)
	err := command.Run()
	if err == nil {
		return nil
	}
	var exit *exec.ExitError
	if errors.As(err, &exit) {
		return fmt.Errorf("open exited with status %d: %w", exit.ExitCode(), err)
	}
	return fmt.Errorf("open could not start: %w", err)
}

func pathRefusalCause() seam.RefusalCause { return seam.RefusalPolicyHold }

func launchFailureCause(ctx context.Context, err error) seam.RefusalCause {
	if errors.Is(ctx.Err(), context.DeadlineExceeded) || errors.Is(err, context.DeadlineExceeded) {
		return seam.RefusalDeadlineExceeded
	}
	if errors.Is(ctx.Err(), context.Canceled) || errors.Is(err, context.Canceled) {
		return seam.RefusalCancelled
	}
	return seam.RefusalDependencyUnavailable
}
