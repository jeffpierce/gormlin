package runartifacts

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"encoding/json"
	"errors"
	"path/filepath"
	"runtime"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type capturedVersion struct {
	input                          seam.RunArtifactFileInput
	path, repository, commit, mode string
	commitScope                    string
	exists                         bool
	ref                            objects.Ref
}

func (s *Store) PublishRunArtifacts(ctx context.Context, caller seam.RunArtifactCaller, request seam.RunArtifactPublishCommand) (seam.RunArtifactPublication, error) {
	if s == nil || s.ledger == nil || s.callers == nil || request.RunID == "" || request.RunID != caller.RunID ||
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
	raw, err := json.Marshal(struct {
		Caller  seam.RunArtifactCaller
		Request seam.RunArtifactPublishCommand
	}{qualified, request})
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	sum := sha256.Sum256(raw)
	requestDigest := hex.EncodeToString(sum[:])
	versions, err := s.captureVersions(ctx, qualified, request)
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	defer tx.Rollback()
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointTx(ctx, tx, qualified.Endpoint); err != nil {
			return seam.RunArtifactPublication{}, err
		}
	}
	if err = s.requalifyTx(ctx, tx, qualified); err != nil {
		return seam.RunArtifactPublication{}, err
	}
	var saved, publicationID string
	err = tx.QueryRow(ctx, `SELECT request_digest,publication_id FROM run_artifact_publications WHERE operation_id=? AND tool_call_id=?`, string(qualified.OperationID), qualified.ToolCallID).Scan(&saved, &publicationID)
	if err == nil {
		if saved != requestDigest {
			return seam.RunArtifactPublication{}, artifactError("publication_replay_changed", "This accepted tool call already published different run artifacts.")
		}
		return seam.RunArtifactPublication{RunID: qualified.RunID, PublicationID: seam.OpaqueID(publicationID), Files: len(versions), Resources: len(request.Resources), Replayed: true}, nil
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return seam.RunArtifactPublication{}, err
	}
	publication := seam.NewOpaqueID()
	now := time.Now().UTC().Format(time.RFC3339Nano)
	_, err = tx.Exec(ctx, `INSERT INTO run_artifact_publications(publication_id,principal_id,run_id,task_id,attempt_id,work_origin_id,operation_id,tool_call_id,request_digest,intent,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?)`,
		string(publication), string(qualified.PrincipalID), string(qualified.RunID), string(qualified.TaskID), string(qualified.AttemptID), string(qualified.WorkOriginID), string(qualified.OperationID), qualified.ToolCallID, requestDigest, request.Intent, now)
	if err != nil {
		return seam.RunArtifactPublication{}, err
	}
	for i, item := range versions {
		version := seam.NewOpaqueID()
		_, err = tx.Exec(ctx, `INSERT INTO run_artifact_file_versions(version_id,publication_id,ordinal,location_id,location_intent,repository,path,commit_id,commit_scope_json,mode,file_exists,object_digest,object_media_type,object_size,created_at) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`,
			string(version), string(publication), i+1, canonicalLocationID(item.repository, item.input.LocationIntent, item.path), item.input.LocationIntent, item.repository, item.path, item.commit, item.commitScope, item.mode, boolInt(item.exists), item.ref.Digest, item.ref.MediaType, item.ref.Size, now)
		if err != nil {
			return seam.RunArtifactPublication{}, err
		}
	}
	for i, resource := range request.Resources {
		if err = s.validateResourceTx(ctx, tx, qualified, resource); err != nil {
			return seam.RunArtifactPublication{}, err
		}
		_, err = tx.Exec(ctx, `INSERT INTO run_artifact_resource_refs(publication_id,ordinal,kind,resource_id,attempt_id,created_at) VALUES(?,?,?,?,?,?)`, string(publication), i+1, resource.Kind, string(resource.ResourceID), string(resource.AttemptID), now)
		if err != nil {
			return seam.RunArtifactPublication{}, err
		}
	}
	if err = tx.Commit(); err != nil {
		return seam.RunArtifactPublication{}, err
	}
	s.log.InfoContext(ctx, "run artifacts published", "receipt", true, "run_id", qualified.RunID, "publication_id", publication, "operation_id", qualified.OperationID, "task_id", qualified.TaskID, "attempt_id", qualified.AttemptID, "files", len(versions), "resources", len(request.Resources))
	return seam.RunArtifactPublication{RunID: qualified.RunID, PublicationID: publication, Files: len(versions), Resources: len(request.Resources)}, nil
}

func (s *Store) captureVersions(ctx context.Context, caller seam.RunArtifactCaller, request seam.RunArtifactPublishCommand) ([]capturedVersion, error) {
	root := ""
	if caller.Workspace != nil {
		root = caller.Workspace.Selection.Path
	}
	out := make([]capturedVersion, 0, len(request.Files)+len(request.Resources))
	seen := map[string]bool{}
	for _, input := range request.Files {
		item, err := s.captureFile(ctx, root, input)
		if err != nil {
			return nil, err
		}
		key := canonicalLocationID(item.repository, input.LocationIntent, item.path) + "\x00" + item.path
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

func (s *Store) captureFile(ctx context.Context, root string, input seam.RunArtifactFileInput) (capturedVersion, error) {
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
					return item, artifactError("file_repository_address", "The explicit repository path must be relative to the accepted workspace or absolute.")
				}
			}
		}
		repo, err := gitRoot(ctx, address)
		if err != nil {
			return item, artifactError("workspace_git_unobserved", "The explicitly published repository file has no observed repository state; use the outside intent only for a deliberately outside file.")
		}
		absolute, err = workspacePath(repo, input.Path)
		if err != nil {
			return item, err
		}
		item.path, err = relativeRepoPath(repo, absolute)
		if err != nil {
			return item, err
		}
		changed, err := explicitGitChange(ctx, repo, item.path)
		if err != nil || !changed {
			return item, artifactError("file_not_uncommitted", "The explicitly published repository path has no observed current uncommitted change.")
		}
		item.repository = repo
	} else if input.LocationIntent == "outside" && filepath.IsAbs(input.Path) {
		if input.Repository != "" {
			return item, artifactError("file_repository_intent", "An outside file cannot name a repository.")
		}
		absolute = filepath.Clean(input.Path)
		item.path = absolute
	} else {
		return item, artifactError("file_location", "A workspace path must be relative; an outside path must be absolute and explicitly declared.")
	}
	data, mode, err := readFile(ctx, absolute)
	if err != nil {
		return item, artifactError("file_read", "The explicitly published file could not be read.")
	}
	item.mode = mode
	item.ref, err = s.objects.Put(ctx, data, mediaTypeForPath(absolute))
	if err != nil {
		return item, err
	}
	return item, nil
}

func boolInt(value bool) int {
	if value {
		return 1
	}
	return 0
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
