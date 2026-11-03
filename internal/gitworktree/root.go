package gitworktree

import "path/filepath"

// RootFor is the one folder that holds DAG worker worktrees for a data root:
// a sibling of the data root named after it, <parent>/<base>-worktrees
// (%LOCALAPPDATA%\Gormlin-worktrees beside %LOCALAPPDATA%\Gormlin). A worktree
// is an agent work area, so it must lie outside the data root, which the agent
// sandbox hides from every agent child process. The folder is created on
// demand by Create.
func RootFor(dataRoot string) (string, error) {
	clean := filepath.Clean(dataRoot)
	parent := filepath.Dir(clean)
	if !filepath.IsAbs(clean) || parent == clean {
		return "", fail("worktree_root", "Data root %q has no parent folder to hold worktrees beside it.", dataRoot)
	}
	return filepath.Join(parent, filepath.Base(clean)+"-worktrees"), nil
}
