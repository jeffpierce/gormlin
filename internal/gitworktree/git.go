// Package gitworktree runs the git operations behind DAG worker isolation:
// one worktree and branch per worker attempt off the run's base commit, and
// the merge of a landed task branch onto the base branch.
package gitworktree

import (
	"bytes"
	"context"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/procspawn"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const gitTimeout = 60 * time.Second

// Code is the typed cause of every failure here, so a caller reads the cause
// from the error and never from git's stderr.
const Code seam.Code = "ERR-WORKTREE"

func fail(typ, msg string, args ...any) error {
	return seam.TypedError{Code: Code, Phase: seam.PhaseValidation, Retryability: seam.RetryNever, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: fmt.Sprintf(msg, args...),
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/gitworktree", Type: typ}}
}

// run executes one git command in dir and returns trimmed stdout. A failure
// carries git's bounded stderr, because that is the only statement of cause.
func run(ctx context.Context, log *slog.Logger, dir string, args ...string) (string, error) {
	out, err := runRaw(ctx, log, dir, args...)
	return strings.TrimSpace(out), err
}

// runRaw is run without trimming, for NUL-separated output whose first byte may be a space.
func runRaw(ctx context.Context, log *slog.Logger, dir string, args ...string) (string, error) {
	ctx, cancel := context.WithTimeout(ctx, gitTimeout)
	defer cancel()
	// Long paths on for every command: a repository file deep enough to cross
	// the Windows 260-character limit under a worktree folder would otherwise
	// fail add, status and remove of that same worktree. Other systems ignore it.
	cmd := procspawn.CommandContext(ctx, "git", append([]string{"-C", dir, "-c", "core.longpaths=true"}, args...)...)
	hide(cmd)
	for _, entry := range os.Environ() {
		if !strings.HasPrefix(strings.ToUpper(entry), "GIT_") {
			cmd.Env = append(cmd.Env, entry)
		}
	}
	cmd.Env = append(cmd.Env, "GIT_TERMINAL_PROMPT=0")
	var out, errb bytes.Buffer
	cmd.Stdout, cmd.Stderr = &out, &errb
	started := time.Now()
	err := cmd.Run()
	if log != nil {
		log.Debug("git invoked", "module", "gitworktree", "dir", dir, "verb", args[0], "duration_ms", time.Since(started).Milliseconds(), "ok", err == nil)
	}
	if err != nil {
		stderr := strings.TrimSpace(errb.String())
		if len(stderr) > 1024 {
			stderr = stderr[:1024]
		}
		return out.String(), fmt.Errorf("git %s: %w: %s", args[0], err, stderr)
	}
	return out.String(), nil
}

// Base is the repository state a run's worktrees branch from.
type Base struct {
	Repo   string `json:"repo"`   // top level of the checkout the run was started in
	Ref    string `json:"ref"`    // checked-out branch, e.g. refs/heads/main
	Commit string `json:"commit"` // HEAD of that branch when the run first needed a worktree
}

// Inspect reports the Base of the git checkout containing dir. found is false
// when dir is not inside a git work tree (no isolation is possible or needed).
// A checkout with a detached HEAD is an error: there is no base branch to land on.
func Inspect(ctx context.Context, log *slog.Logger, dir string) (base Base, found bool, err error) {
	if _, statErr := os.Stat(dir); statErr != nil {
		return Base{}, false, fail("workspace_missing", "The run workspace %q is not available: %v", dir, statErr)
	}
	top, err := run(ctx, log, dir, "rev-parse", "--show-toplevel")
	if err != nil {
		return Base{}, false, nil
	}
	ref, err := run(ctx, log, top, "symbolic-ref", "--quiet", "HEAD")
	if err != nil {
		return Base{}, false, fail("detached_head", "The run workspace %q has a detached HEAD, so there is no base branch for worker changes to land on.", top)
	}
	commit, err := run(ctx, log, top, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return Base{}, false, fail("no_base_commit", "The run workspace %q has no commit to branch from.", top)
	}
	return Base{Repo: top, Ref: ref, Commit: commit}, true, nil
}
