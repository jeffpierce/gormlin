package runartifacts

import (
	"context"
	"path/filepath"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func commitRoot(ctx context.Context, workspace string, request seam.RunArtifactCommitInput) (string, error) {
	address := workspace
	if request.Repository != "" {
		address = request.Repository
		if !filepath.IsAbs(address) {
			var err error
			address, err = workspacePath(workspace, address)
			if err != nil {
				return "", artifactError("commit_repository_address", "The explicit repository path must be relative to the accepted workspace or absolute.")
			}
		}
	}
	root, err := gitRoot(ctx, address)
	if err != nil {
		return "", artifactError("commit_repository", "A commit can only be published from the accepted workspace repository.")
	}
	return root, nil
}

func (s *Store) captureCommit(ctx context.Context, caller seam.RunArtifactCaller, workspace string, request seam.RunArtifactCommitInput) ([]capturedVersion, error) {
	root, err := commitRoot(ctx, workspace, request)
	if err != nil {
		return nil, err
	}
	if ctx, err = tools.WithProjectRepository(ctx, "jobs", "run_artifacts_publish", root); err != nil {
		return nil, err
	}
	if strings.HasPrefix(request.Commit, "-") || len(request.Paths) == 0 {
		return nil, artifactError("commit_shape", "A committed publication requires an exact commit and explicit paths.")
	}
	resolved, err := git(ctx, root, "rev-parse", "--verify", "--end-of-options", request.Commit+"^{commit}")
	if err != nil {
		return nil, artifactError("commit_unobserved", "The requested Git commit could not be verified.")
	}
	commit := strings.TrimSpace(string(resolved))
	if len(commit) != 40 && len(commit) != 64 {
		return nil, artifactError("commit_identity", "Git did not return a full commit identity.")
	}
	commitScope := s.observeCommitScope(ctx, caller, root, commit)
	seen := map[string]bool{}
	out := make([]capturedVersion, 0, len(request.Paths))
	for _, literal := range request.Paths {
		absolute, err := workspacePath(root, literal)
		if err != nil {
			return nil, err
		}
		if err := tools.CheckProjectRead(ctx, "jobs", "run_artifacts_publish", absolute); err != nil {
			return nil, err
		}
		if err := tools.CheckLocalRead(ctx, absolute); err != nil {
			return nil, err
		}
		path, err := relativeRepoPath(root, absolute)
		if err != nil {
			return nil, err
		}
		if seen[path] {
			return nil, artifactError("commit_duplicate_path", "The committed publication repeats a path.")
		}
		seen[path] = true
		// Resolve the exact literal entry before asking Git for content. git
		// show on a directory would list children outside the manifest.
		modeRaw, err := git(ctx, root, "--literal-pathspecs", "ls-tree", "-z", commit, "--", path)
		if err != nil {
			return nil, artifactError("commit_mode_unobserved", "The exact committed file mode could not be verified.")
		}
		if len(modeRaw) == 0 {
			return nil, artifactError("commit_file_missing", "A requested path is absent from the exact Git commit.")
		}
		entry := strings.TrimRight(string(modeRaw), "\x00")
		parts := strings.SplitN(entry, "\t", 2)
		fields := strings.Fields(parts[0])
		if len(parts) != 2 || len(fields) != 3 || parts[1] != path || (tools.HasLocalReadRules(ctx) && fields[1] != "blob") {
			return nil, artifactError("commit_path_mismatch", "The Git tree entry did not match the explicit path.")
		}
		var data []byte
		if tools.HasLocalReadRules(ctx) {
			data, err = git(ctx, root, "cat-file", "blob", fields[2])
		} else {
			data, err = git(ctx, root, "show", commit+":"+path)
		}
		if err != nil {
			return nil, artifactError("commit_file_missing", "A requested path is absent from the exact Git commit.")
		}
		ref, err := s.objects.Put(ctx, data, mediaTypeForPath(path))
		if err != nil {
			return nil, err
		}
		out = append(out, capturedVersion{input: seam.RunArtifactFileInput{Path: path, LocationIntent: "workspace"}, path: path, repository: root, commit: commit, commitScope: commitScope, mode: fields[0], exists: true, ref: ref})
	}
	if err := tools.ConfirmProjectRepository(ctx, "jobs", "run_artifacts_publish"); err != nil {
		return nil, err
	}
	return out, nil
}
