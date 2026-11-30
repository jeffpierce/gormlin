package runartifacts

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// branchGitDir is where an attempt branch is read: the repository's shared git
// directory when the run recorded it (refs outlive every linked checkout), else
// the recorded base checkout, which a run recorded before CommonDir existed
// can only read while that checkout is still there.
func branchGitDir(origin *seam.WorktreeOrigin) string {
	if origin.CommonDir != "" {
		return origin.CommonDir
	}
	return origin.Repo
}

func observeBranchPath(ctx context.Context, item pathIdentity) pathObservation {
	out := pathObservation{}
	ref := "refs/heads/" + item.branch
	commit, err := git(ctx, item.branchRepo, "rev-parse", "--verify", ref+"^{commit}")
	if err != nil {
		return out
	}
	out.BranchCommit = strings.TrimSpace(string(commit))
	content, err := git(ctx, item.branchRepo, "show", ref+":"+item.path)
	if err != nil {
		out.Known = true
		return out
	}
	out.Known, out.Exists, out.Digest = true, true, digest(content)
	return out
}
