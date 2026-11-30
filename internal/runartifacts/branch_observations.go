package runartifacts

import (
	"context"
	"strings"
)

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
