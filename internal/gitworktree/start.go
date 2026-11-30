package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"os/exec"
	"strings"
)

// Predecessor is one task whose code a dependent worktree must contain: the
// branch its successful attempt left, and that attempt's worktree path ("" when
// unknown), read only to warn about work it left uncommitted.
type Predecessor struct {
	Task         string
	Branch       string
	Path         string
	DiscardedTip string // verified start commit when DAG recorded a successful empty discard
}

// PredecessorStart is what one predecessor contributed to a start commit.
// Outcome is one of: no_commits
// (its tip is the run base), contained (already reachable from the start),
// fast_forward (the start moved to its tip) or merged (a merge commit joins it).
type PredecessorStart struct {
	Task        string
	Branch      string
	Tip         string
	Outcome     string
	Uncommitted int // changes left uncommitted in its worktree, which the dependent does not see; -1 unreadable
}

// StartConflictError is a predecessor branch that does not merge with the
// start built so far. Into may be a synthetic commit. No worktree or ref was created.
type StartConflictError struct {
	Task   string
	Branch string
	Tip    string
	Into   string
	Files  []string
	Index  int // position in the full ordered input snapshot
}

func (e *StartConflictError) Error() string {
	return fmt.Sprintf("predecessor %s (branch %s at %s) conflicts with the dependent's start %s in: %s",
		e.Task, e.Branch, e.Tip, e.Into, strings.Join(e.Files, ", "))
}

// ResolveStart is the commit a dependent's worktree starts at: the run base,
// moved to or merged with each predecessor's branch tip in the given order.
// One contributing predecessor is a plain start at its tip; a second one is
// joined with a merge commit computed by git merge-tree, so no checkout is
// touched. On conflict the second return value contains all input tips,
// including the conflicting tip and any that were not yet folded.
func ResolveStart(ctx context.Context, log *slog.Logger, base Base, preds []Predecessor) (string, []PredecessorStart, error) {
	out := make([]PredecessorStart, 0, len(preds))
	for _, p := range preds {
		ps := PredecessorStart{Task: p.Task, Branch: p.Branch, Uncommitted: uncommitted(ctx, log, p.Path)}
		tip, found, err := branchTip(ctx, log, base.Repo, p.Branch)
		if err != nil {
			return "", out, fail("start_predecessor_unreadable", "Cannot read predecessor %s branch %q: %v", p.Task, p.Branch, err)
		}
		if !found {
			if p.DiscardedTip == "" {
				return "", out, fail("start_predecessor_ref_missing", "Predecessor %s branch %q is missing without a recorded empty discard.", p.Task, p.Branch)
			}
			tip, err = run(ctx, log, base.Repo, "rev-parse", "--verify", "--end-of-options", p.DiscardedTip+"^{commit}")
			if err != nil || tip != p.DiscardedTip {
				return "", out, fail("start_predecessor_tip_missing", "Cannot verify predecessor %s branch %q at recorded discard tip %s: %v", p.Task, p.Branch, p.DiscardedTip, err)
			}
		}
		ps.Tip = tip
		if ps.Uncommitted != 0 && log != nil {
			log.Warn("predecessor worktree has uncommitted work the dependent will not contain", "module", "gitworktree", "task", p.Task,
				"branch", p.Branch, "path", p.Path, "uncommitted", ps.Uncommitted, "effect", "only committed predecessor work reaches the dependent; -1 means unreadable")
		}
		out = append(out, ps)
	}
	return foldStart(ctx, log, base, out, base.Commit, 0)
}

// foldStart joins the supplied immutable tips, preserving their full snapshot
// and absolute conflict index even when a resolved prefix skips earlier tips.
func foldStart(ctx context.Context, log *slog.Logger, base Base, out []PredecessorStart, current string, from int) (string, []PredecessorStart, error) {
	for i := from; i < len(out); i++ {
		ps := &out[i]
		if ps.Tip == base.Commit {
			ps.Outcome = "no_commits"
			continue
		}
		outcome, err := joinTip(ctx, log, base.Repo, &current, *ps)
		if err != nil {
			var conflict *StartConflictError
			if errors.As(err, &conflict) {
				conflict.Index = i
			}
			return "", out, err
		}
		ps.Outcome = outcome
	}
	return current, out, nil
}

// joinTip folds one predecessor tip into *current and names how.
func joinTip(ctx context.Context, log *slog.Logger, repo string, current *string, p PredecessorStart) (string, error) {
	tip := p.Tip
	if ok, err := isAncestor(ctx, log, repo, tip, *current); err != nil {
		return "", err
	} else if ok {
		return "contained", nil
	}
	if ok, err := isAncestor(ctx, log, repo, *current, tip); err != nil {
		return "", err
	} else if ok {
		*current = tip
		return "fast_forward", nil
	}
	raw, err := runRaw(ctx, log, repo, "--no-replace-objects", "merge-tree", "--write-tree", "--name-only", "--no-messages", "-z", *current, tip)
	fields := strings.Split(raw, "\x00")
	switch code := exitCode(err); {
	case err == nil:
	case code == 1:
		var files []string
		seen := map[string]bool{}
		for _, f := range fields[1:] {
			if f != "" && !seen[f] {
				seen[f] = true
				files = append(files, f)
			}
		}
		conflict := &StartConflictError{Task: p.Task, Branch: p.Branch, Tip: tip, Into: *current, Files: files}
		if log != nil {
			log.Warn("dependent start merge conflicts", "module", "gitworktree", "repo", repo, "task", p.Task, "branch", p.Branch,
				"predecessor_tip", tip, "into_commit", *current, "files", files, "effect", "no worktree or ref created")
		}
		return "", conflict
	default:
		return "", fail("start_merge", "Cannot merge predecessor %s (%s at %s) into %s: %v", p.Task, p.Branch, tip, *current, err)
	}
	tree := strings.TrimSpace(fields[0])
	message := fmt.Sprintf("Gormlin: start from predecessor %s\n\nGormlin-Predecessor-Branch: %s", p.Task, p.Branch)
	// The exact prefix must be reproducible after Git prunes unreachable objects.
	env := []string{
		"GIT_AUTHOR_NAME=Gormlin", "GIT_AUTHOR_EMAIL=gormlin@localhost", "GIT_AUTHOR_DATE=@1 +0000",
		"GIT_COMMITTER_NAME=Gormlin", "GIT_COMMITTER_EMAIL=gormlin@localhost", "GIT_COMMITTER_DATE=@1 +0000",
	}
	commit, err := runRawEnv(ctx, log, repo, env, "--no-replace-objects",
		"-c", "commit.gpgSign=false", "-c", "i18n.commitEncoding=UTF-8",
		"commit-tree", tree, "-p", *current, "-p", tip, "-m", message)
	if err != nil {
		return "", fail("start_merge_commit", "Cannot write the merge of predecessor %s into %s: %v", p.Task, *current, err)
	}
	*current = strings.TrimSpace(commit)
	return "merged", nil
}

func isAncestor(ctx context.Context, log *slog.Logger, repo, a, b string) (bool, error) {
	_, err := run(ctx, log, repo, "--no-replace-objects", "merge-base", "--is-ancestor", a, b)
	switch exitCode(err) {
	case 0:
		return err == nil, nil
	case 1:
		return false, nil
	}
	return false, fail("start_ancestry", "Cannot tell whether %s is an ancestor of %s: %v", a, b, err)
}

// IsAncestor reports whether commit a is an ancestor of commit b.
func IsAncestor(ctx context.Context, log *slog.Logger, repo, a, b string) (bool, error) {
	return isAncestor(ctx, log, repo, a, b)
}

// exitCode is git's exit status: 0 for no error, -1 when it did not exit.
func exitCode(err error) int {
	if err == nil {
		return 0
	}
	var command *commandError
	var exit *exec.ExitError
	if errors.As(err, &command) && errors.As(command.cause, &exit) {
		return exit.ExitCode()
	}
	return -1
}

// uncommitted counts the changes a predecessor left uncommitted (ignored
// files excluded); 0 when its worktree is gone, -1 when it cannot be read.
func uncommitted(ctx context.Context, log *slog.Logger, path string) int {
	if path == "" {
		return 0
	}
	if _, err := os.Stat(path); errors.Is(err, os.ErrNotExist) {
		return 0
	} else if err != nil {
		return -1
	}
	out, err := runRaw(ctx, log, path, "status", "--porcelain", "--no-renames", "-z")
	if err != nil {
		return -1
	}
	return strings.Count(out, "\x00")
}
