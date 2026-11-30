package gitworktree

import (
	"context"
	"errors"
	"log/slog"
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

// RemoveUntrackedOutput removes only top-level build output and refuses to
// touch any tracked path under it; this lets older checkouts be retired safely.
func RemoveUntrackedOutput(ctx context.Context, logger *slog.Logger, path string) error {
	_, err := runRaw(ctx, logger, path, "clean", "-fdx", "--", "out/")
	return err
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
