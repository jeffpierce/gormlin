package gitworktree

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Registration struct{ Path, Branch string }

// RegistrationAt reports the exact canonical path and branch in the common
// repo's LINKED-worktree table. The primary checkout (the first porcelain row)
// is never a registration: asking about its path is an error, so no caller can
// mistake the user's own checkout for a disposable one. Path/name conventions
// are not ownership evidence; see OwnsLinkedCheckout for that.
func RegistrationAt(ctx context.Context, logger *slog.Logger, repo, path string) (Registration, bool, error) {
	primary, rows, err := registrations(ctx, logger, repo)
	if err != nil {
		return Registration{}, false, err
	}
	if samePath(primary.Path, path) {
		return Registration{}, false, fail("worktree_primary_checkout", "Path %q is the primary checkout of repository %q, not a linked worktree.", path, repo)
	}
	var found Registration
	count := 0
	for _, row := range rows {
		if samePath(row.Path, path) {
			found = row
			count++
		}
	}
	if count > 1 {
		return Registration{}, false, errors.New("git worktree list returned duplicate registrations for exact path")
	}
	return found, count == 1, nil
}

// OwnsLinkedCheckout proves that the folder at path is the linked checkout git
// registered for it: path/.git is a file whose gitdir lives under the repo's
// common directory (worktrees/<name>), and that gitdir's back-pointer names
// path/.git. owned=false carries the reason; err is only an unreadable state.
func OwnsLinkedCheckout(ctx context.Context, logger *slog.Logger, repo, path string) (owned bool, reason string, err error) {
	dotGit := filepath.Join(path, ".git")
	info, statErr := os.Lstat(dotGit)
	if statErr != nil {
		if errors.Is(statErr, os.ErrNotExist) {
			return false, "dot_git_missing", nil
		}
		return false, "", statErr
	}
	if !info.Mode().IsRegular() {
		return false, "dot_git_not_a_linked_checkout_pointer", nil
	}
	raw, err := os.ReadFile(dotGit)
	if err != nil {
		return false, "", err
	}
	line := strings.TrimSpace(string(raw))
	if !strings.HasPrefix(line, "gitdir:") {
		return false, "dot_git_has_no_gitdir", nil
	}
	gitDir := strings.TrimSpace(strings.TrimPrefix(line, "gitdir:"))
	if !filepath.IsAbs(gitDir) {
		gitDir = filepath.Join(path, gitDir)
	}
	common, err := commonDir(repo)
	if err != nil {
		return false, "", err
	}
	if !samePath(filepath.Dir(gitDir), filepath.Join(common, "worktrees")) {
		return false, "gitdir_outside_repository_worktrees", nil
	}
	back, err := os.ReadFile(filepath.Join(gitDir, "gitdir"))
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return false, "gitdir_back_pointer_missing", nil
		}
		return false, "", err
	}
	if !samePath(strings.TrimSpace(string(back)), dotGit) {
		return false, "gitdir_back_pointer_names_other_checkout", nil
	}
	return true, "", nil
}

// registrations returns the primary checkout row and the linked rows.
func registrations(ctx context.Context, logger *slog.Logger, repo string) (Registration, []Registration, error) {
	raw, err := runRaw(ctx, logger, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return Registration{}, nil, err
	}
	var rows []Registration
	var row Registration
	for _, line := range strings.Split(strings.ReplaceAll(raw, "\r\n", "\n"), "\n") {
		if line == "" {
			if row.Path != "" {
				rows = append(rows, row)
				row = Registration{}
			}
			continue
		}
		if strings.HasPrefix(line, "worktree ") {
			row.Path = strings.TrimPrefix(line, "worktree ")
		}
		if strings.HasPrefix(line, "branch ") {
			row.Branch = strings.TrimPrefix(line, "branch refs/heads/")
		}
	}
	if row.Path != "" {
		rows = append(rows, row)
	}
	if len(rows) == 0 {
		return Registration{}, nil, fmt.Errorf("git worktree list --porcelain returned no primary checkout for %q", repo)
	}
	// Git names the main checkout after the git folder it was given, which is
	// hostgit's private one.
	common, err := commonDir(repo)
	if err != nil {
		return Registration{}, nil, err
	}
	if rows[0].Path = common; filepath.Base(common) == ".git" {
		rows[0].Path = filepath.Dir(common)
	}
	return rows[0], rows[1:], nil
}

func samePath(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b) || strings.EqualFold(longWorktreePath(a), longWorktreePath(b))
	}
	return a == b
}

// PathWithin reports whether path is root or lies beneath it, comparing the way
// the platform's filesystem does (case-insensitively on Windows).
func PathWithin(root, path string) bool {
	root, _ = filepath.Abs(root)
	path, _ = filepath.Abs(path)
	root, path = filepath.Clean(root), filepath.Clean(path)
	if runtime.GOOS == "windows" {
		root, path = strings.ToLower(root), strings.ToLower(path)
	}
	rel, err := filepath.Rel(root, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator)) && !filepath.IsAbs(rel)
}
