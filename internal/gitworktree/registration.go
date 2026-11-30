package gitworktree

import (
	"context"
	"log/slog"
	"os"
	"path/filepath"
	"runtime"
	"strings"
)

type Registration struct{ Path, Branch string }

// Registered reports the exact canonical path and branch in the common repo's
// linked-worktree table. Path/name conventions are not ownership evidence.
func RegistrationAt(ctx context.Context, logger *slog.Logger, repo, path string) (Registration, bool, error) {
	rows, err := registrations(ctx, logger, repo)
	if err != nil {
		return Registration{}, false, err
	}
	for _, row := range rows {
		if samePath(row.Path, path) {
			return row, true, nil
		}
	}
	return Registration{}, false, nil
}

// ResidualOwned proves that an unregistered leftover's .git file points into
// this repository's worktree admin directory. It is used only after Git has
// already removed the registration but left the folder behind.
func ResidualOwned(repo, path string) (bool, error) {
	marker := filepath.Join(path, ".git")
	info, err := os.Stat(marker)
	if err != nil {
		return false, err
	}
	if !info.Mode().IsRegular() {
		return false, nil
	}
	b, err := os.ReadFile(marker)
	if err != nil {
		return false, err
	}
	line := strings.TrimSpace(string(b))
	if !strings.HasPrefix(strings.ToLower(line), "gitdir:") {
		return false, nil
	}
	admin := strings.TrimSpace(line[len("gitdir:"):])
	if !filepath.IsAbs(admin) {
		admin = filepath.Join(path, admin)
	}
	admin, err = filepath.Abs(admin)
	if err != nil {
		return false, err
	}
	commonDir, err := runRaw(context.Background(), nil, repo, "rev-parse", "--git-common-dir")
	if err != nil {
		return false, err
	}
	commonDir = strings.TrimSpace(commonDir)
	if !filepath.IsAbs(commonDir) {
		commonDir = filepath.Join(repo, commonDir)
	}
	worktrees := filepath.Join(commonDir, "worktrees")
	parent := filepath.Dir(admin)
	return samePath(parent, worktrees), nil
}

func RemoveResidual(ctx context.Context, logger *slog.Logger, repo, path string) error {
	if err := os.RemoveAll(path); err != nil {
		return err
	}
	_, err := run(ctx, logger, repo, "worktree", "prune")
	return err
}

// RemoveUntrackedOutput removes only top-level build output and refuses to
// touch any tracked path under it; this lets older checkouts be retired safely.
func RemoveUntrackedOutput(ctx context.Context, logger *slog.Logger, path string) error {
	tracked, err := runRaw(ctx, logger, path, "ls-files", "-z", "--", "out")
	if err != nil {
		return err
	}
	if tracked != "" {
		return nil
	}
	return os.RemoveAll(filepath.Join(path, "out"))
}

func registrations(ctx context.Context, logger *slog.Logger, repo string) ([]Registration, error) {
	raw, err := runRaw(ctx, logger, repo, "worktree", "list", "--porcelain")
	if err != nil {
		return nil, err
	}
	var rows []Registration
	var row Registration
	for _, line := range strings.Split(raw, "\n") {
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
	return rows, nil
}

func samePath(a, b string) bool {
	a, _ = filepath.Abs(a)
	b, _ = filepath.Abs(b)
	a, b = filepath.Clean(a), filepath.Clean(b)
	if runtime.GOOS == "windows" {
		return strings.EqualFold(a, b)
	}
	return a == b
}
