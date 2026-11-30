package dag

import (
	"context"
	"log/slog"
	"os"

	"github.com/jeffpierce/gormlin/internal/gitworktree"
)

// nestedRepositoryHold is "" only when the nested run's branches stay readable
// after the checkout at wt is removed: its recorded common git directory is
// set, exists, and lies outside that checkout. A common directory inside the
// checkout (an independent repository the run was started in, say under the
// checkout's ignored out/) is deleted with it, so the checkout stays. Anything
// that cannot be established keeps the checkout, and says why.
func nestedRepositoryHold(ctx context.Context, log *slog.Logger, nested *runDoc, wt *worktreeDoc) string {
	if nested.WorktreeBase == nil || nested.WorktreeBase.CommonDir == "" {
		return "nested_run_repository_not_durable"
	}
	common := nested.WorktreeBase.CommonDir
	if gitworktree.PathWithinResolved(wt.Path, common) {
		log.InfoContext(ctx, "DAG startup nested run keeps its repository inside the checkout", "module", "dag", "nested_run_id", nested.RunID, "path", wt.Path, "common_dir", common)
		return "nested_run_repository_inside_checkout"
	}
	if info, err := os.Stat(common); err != nil || !info.IsDir() {
		log.InfoContext(ctx, "DAG startup nested run's common git directory is not readable", "module", "dag", "nested_run_id", nested.RunID, "path", wt.Path, "common_dir", common, "stat_error", errText(err))
		return "nested_run_repository_not_durable"
	}
	return ""
}

func errText(err error) string {
	if err == nil {
		return "not a directory"
	}
	return err.Error()
}
