package gitworktree

import (
	"context"
	"errors"
	"log/slog"
	"os"
	"path/filepath"
)

// instructionFiles are the root files that carry a repository's rules for
// agents. A repository often keeps them untracked and ignored, so git worktree
// add never materializes them and a worker in the worktree cannot read them.
var instructionFiles = []string{"CLAUDE.md", "AGENTS.md"}

const maxInstructionBytes = 4 << 20

// copyInstructions copies each instruction file from the source checkout root
// into a new worktree root as a regular file with the source's content (a
// symbolic link is read through, never recreated). A file already in the
// worktree is never overwritten, and only a file git ignores in the worktree
// is copied, so a copy can never become part of the task's changeset. A copy
// failure is logged and never fails worktree creation.
func copyInstructions(ctx context.Context, log *slog.Logger, repo, path string) {
	if log == nil {
		log = slog.Default()
	}
	l := log.With("module", "gitworktree", "repo", repo, "path", path)
	var copied, skipped []string
	for _, name := range instructionFiles {
		reason, err := copyInstruction(ctx, log, repo, path, name)
		switch {
		case err != nil:
			l.Warn("worktree instruction file not copied", "file", name, "cause", err.Error(), "effect", "the worker in this worktree cannot read it; worktree created anyway")
			skipped = append(skipped, name+":copy_failed")
		case reason != "":
			skipped = append(skipped, name+":"+reason)
		default:
			copied = append(copied, name)
		}
	}
	l.Info("worktree instruction files", "receipt", true, "copied", copied, "skipped", skipped)
}

// copyInstruction copies one file, or returns why it was skipped.
func copyInstruction(ctx context.Context, log *slog.Logger, repo, path, name string) (string, error) {
	dst := filepath.Join(path, name)
	if _, err := os.Lstat(dst); err == nil {
		return "present_in_worktree", nil
	} else if !errors.Is(err, os.ErrNotExist) {
		return "", err
	}
	info, err := os.Stat(filepath.Join(repo, name))
	if errors.Is(err, os.ErrNotExist) {
		return "absent_in_source", nil
	} else if err != nil {
		return "", err
	}
	if !info.Mode().IsRegular() || info.Size() > maxInstructionBytes {
		return "source_not_small_regular_file", nil
	}
	_, err = run(ctx, log, path, "check-ignore", "--quiet", "--", name)
	switch exitCode(err) {
	case 0:
	case 1:
		log.Warn("worktree instruction file not copied: git does not ignore it here", "module", "gitworktree", "path", path, "file", name,
			"effect", "a copy would show as an untracked change and join the task's changeset")
		return "not_ignored", nil
	default:
		return "", err
	}
	data, err := os.ReadFile(filepath.Join(repo, name))
	if err != nil {
		return "", err
	}
	f, err := os.OpenFile(dst, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o644)
	if err != nil {
		return "", err
	}
	_, err = f.Write(data)
	if closeErr := f.Close(); err == nil {
		err = closeErr
	}
	if err != nil {
		_ = os.Remove(dst) // never leave a partial copy that looks like the rules
	}
	return "", err
}
