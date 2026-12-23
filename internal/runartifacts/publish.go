package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type capturedVersion struct {
	input                          seam.RunArtifactFileInput
	path, repository, commit, mode string
	commitScope                    string
	exists                         bool
	ref                            objects.Ref
}

func (s *Store) PublishRunArtifacts(ctx context.Context, caller seam.RunArtifactCaller, request seam.RunArtifactPublishCommand) (seam.RunArtifactPublication, error) {
	if s == nil || s.mem == nil || s.callers == nil || request.RunID == "" || request.RunID != caller.RunID ||
		!utf8.ValidString(request.Intent) || strings.TrimSpace(request.Intent) == "" || len(request.Intent) > 4096 ||
		len(request.Files)+len(request.Commits)+len(request.Resources) == 0 || len(request.Files) > 128 || len(request.Resources) > 128 || len(request.Commits) > 32 {
		return seam.RunArtifactPublication{}, artifactError("publication_shape", "The run artifact publication request is incomplete or exceeds its bound.")
	}
	qualified, err := s.callers.QualifyRunArtifactCaller(ctx, caller)
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	workspaceRoot := ""
	if qualified.Workspace != nil {
		workspaceRoot = qualified.Workspace.Selection.Path
	}
	needsWorkspace := false
	for _, commit := range request.Commits {
		if commit.Repository == "" || !filepath.IsAbs(commit.Repository) {
			needsWorkspace = true
		}
	}
	for _, file := range request.Files {
		if file.LocationIntent == "workspace" && (file.Repository == "" || !filepath.IsAbs(file.Repository)) {
			needsWorkspace = true
		}
	}
	if needsWorkspace && workspaceRoot == "" {
		return seam.RunArtifactPublication{}, artifactError("workspace_unavailable", "The accepted run has no retained workspace selection.")
	}
	versions, err := s.captureVersions(ctx, qualified, request)
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	for _, resource := range request.Resources {
		if err = s.validateResource(ctx, qualified, resource); err != nil {
			return seam.RunArtifactPublication{}, err
		}
	}
	publication := seam.NewOpaqueID()
	now := time.Now().UTC()
	record := &publicationRecord{ID: publication, Principal: qualified.PrincipalID, Run: qualified.RunID, Task: qualified.TaskID,
		Attempt: qualified.AttemptID, WorkOrigin: qualified.WorkOriginID, Operation: qualified.OperationID, ToolCall: qualified.ToolCallID,
		Intent: request.Intent, Created: now, Resources: append([]seam.RunArtifactResourceInput(nil), request.Resources...)}
	for _, item := range versions {
		record.Versions = append(record.Versions, versionRecord{ID: seam.NewOpaqueID(),
			LocationID: canonicalLocationID(item.repository, item.input.LocationIntent, item.path), Intent: item.input.LocationIntent,
			Repository: item.repository, Path: item.path, Commit: item.commit, CommitScope: item.commitScope, Mode: item.mode,
			Exists: item.exists, Digest: item.ref.Digest, Media: item.ref.MediaType, Size: item.ref.Size, Created: now})
	}
	raw, err := json.Marshal(record)
	if err == nil {
		err = s.sources.AppendPublication(ctx, qualified.RunID, raw)
	}
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	s.log.InfoContext(ctx, "run artifacts published", "run_id", qualified.RunID, "publication_id", publication, "operation_id", qualified.OperationID, "task_id", qualified.TaskID, "attempt_id", qualified.AttemptID, "files", len(versions), "resources", len(request.Resources))
	return seam.RunArtifactPublication{RunID: qualified.RunID, PublicationID: publication, Files: len(versions), Resources: len(request.Resources)}, nil
}

func (s *Store) captureVersions(ctx context.Context, caller seam.RunArtifactCaller, request seam.RunArtifactPublishCommand) ([]capturedVersion, error) {
	root := ""
	if caller.Workspace != nil {
		root = caller.Workspace.Selection.Path
	}
	if tools.HasLocalReadRules(ctx) {
		if err := admitPublication(ctx, root, request); err != nil {
			return nil, err
		}
	}
	out := make([]capturedVersion, 0, len(request.Files)+len(request.Resources))
	seen := map[string]bool{}
	for _, input := range request.Files {
		item, err := s.captureFile(ctx, root, input)
		if err != nil {
			return nil, err
		}
		key := canonicalLocationID(item.repository, item.input.LocationIntent, item.path) + "\x00" + item.path
		if seen[key] {
			return nil, artifactError("duplicate_file", "The publication repeats one logical file path.")
		}
		seen[key] = true
		out = append(out, item)
	}
	for _, commit := range request.Commits {
		items, err := s.captureCommit(ctx, caller, root, commit)
		if err != nil {
			return nil, err
		}
		for _, item := range items {
			key := canonicalLocationID(item.repository, "workspace", item.path) + "\x00" + item.path + "\x00" + item.commit
			if seen[key] {
				return nil, artifactError("duplicate_commit_file", "The publication repeats one committed file version.")
			}
			seen[key] = true
			out = append(out, item)
		}
	}
	return out, nil
}

func fileAddress(ctx context.Context, root string, input seam.RunArtifactFileInput) (capturedVersion, string, error) {
	item := capturedVersion{input: input, exists: true}
	var absolute string
	if input.LocationIntent == "workspace" {
		address := root
		if input.Repository != "" {
			if filepath.IsAbs(input.Repository) {
				address = filepath.Clean(input.Repository)
			} else {
				var err error
				address, err = workspacePath(root, input.Repository)
				if err != nil {
					return item, "", artifactError("file_repository_address", "The explicit repository path must be relative to the accepted workspace or absolute.")
				}
			}
		}
		repo, err := gitRoot(ctx, address)
		if err != nil {
			return item, "", artifactError("workspace_git_unobserved", "The explicitly published repository file has no observed repository state; use the outside intent only for a deliberately outside file.")
		}
		absolute, err = workspacePath(repo, input.Path)
		if err != nil {
			return item, "", err
		}
		item.path, err = relativeRepoPath(repo, absolute)
		if err != nil {
			return item, "", err
		}
		item.repository = repo
	} else if input.LocationIntent == "outside" && filepath.IsAbs(input.Path) {
		if input.Repository != "" {
			return item, "", artifactError("file_repository_intent", "An outside file cannot name a repository.")
		}
		absolute = filepath.Clean(input.Path)
		item.path = absolute
	} else {
		return item, "", artifactError("file_location", "A workspace path must be relative; an outside path must be absolute and explicitly declared.")
	}
	return item, absolute, nil
}

func (s *Store) captureFile(ctx context.Context, root string, input seam.RunArtifactFileInput) (capturedVersion, error) {
	item, absolute, err := fileAddress(ctx, root, input)
	if err != nil {
		return item, err
	}
	if err := tools.CheckLocalRead(ctx, absolute); err != nil {
		return item, err
	}
	if item.repository != "" {
		repo := item.repository
		changed, err := explicitGitChange(ctx, repo, item.path)
		ignored := false
		if err == nil && !changed {
			ignored, err = gitIgnores(ctx, repo, item.path)
		}
		switch {
		case err != nil || (!changed && !ignored):
			return item, artifactError("file_not_uncommitted", "The explicitly published repository path has no observed current uncommitted change.")
		case ignored:
			// Git never holds this file, and it goes away with its worktree. It is
			// kept as a file outside the repository, which the run lists from the
			// copy made here and not from the checkout.
			s.log.InfoContext(ctx, "run artifact file is ignored by git; kept as a file outside the repository", "repository", repo, "path", item.path)
			item.input.LocationIntent, item.path = "outside", absolute
			item.repository = ""
		}
	}
	if err := tools.CheckProjectRead(ctx, "jobs", "run_artifacts_publish", absolute); err != nil {
		return item, err
	}
	data, mode, err := readFile(ctx, absolute)
	if err != nil {
		var denied interface{ ToolFailureEvidence() *tools.Failure }
		if errors.As(err, &denied) {
			return item, err
		}
		return item, artifactError("file_read", "The explicitly published file could not be read.")
	}
	item.mode = mode
	item.ref, err = s.objects.Put(ctx, data, mediaTypeForPath(absolute))
	if err != nil {
		return item, err
	}
	return item, nil
}

func canonicalLocationID(repository, intent, path string) string {
	if intent == "outside" {
		return digest([]byte("outside\x00" + filepath.Clean(path)))
	}
	base := filepath.ToSlash(filepath.Clean(repository))
	if runtime.GOOS == "windows" {
		base = strings.ToLower(base)
	}
	return digest([]byte("workspace\x00" + base))
}

func mediaTypeForPath(path string) string {
	switch strings.ToLower(filepath.Ext(path)) {
	case ".json":
		return "application/json"
	case ".html", ".htm":
		return "text/html"
	case ".md", ".txt", ".go", ".ts", ".tsx", ".css", ".yaml", ".yml":
		return "text/plain"
	default:
		return "application/octet-stream"
	}
}

// Resolve repository addresses before status, object reads or the first Put.
// A repository argument can name a subdirectory, not the actual Git root.
func admitPublication(ctx context.Context, root string, request seam.RunArtifactPublishCommand) error {
	var paths []string
	for _, input := range request.Files {
		_, absolute, err := fileAddress(ctx, root, input)
		if err != nil {
			return err
		}
		paths = append(paths, absolute)
	}
	for _, input := range request.Commits {
		repository, err := commitRoot(ctx, root, input)
		if err != nil {
			return err
		}
		for _, literal := range input.Paths {
			absolute, err := workspacePath(repository, literal)
			if err != nil {
				return err
			}
			paths = append(paths, absolute)
		}
	}
	return tools.AdmitLocalReads(ctx, paths...)
}
