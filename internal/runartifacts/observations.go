package runartifacts

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type pathObservation struct {
	Known, Changed, Exists bool
	Digest                 string
	BranchCommit           string
}

// observeRunPaths reads only paths already named by retained run publications
// or review manifests. It never enumerates a checkout: Git is asked about the
// named paths of each repository in one status call, and each named file that
// can be read is hashed.
func (s *Store) observeRunPaths(ctx context.Context, run seam.OpaqueID, published []publishedVersion, publishedErr error, review *runReview, catalog *catalogSnapshot, trace *catalogTrace) map[string]pathObservation {
	paths := map[string]pathIdentity{}
	unreleasedAttempts := map[seam.OpaqueID]bool{}
	s.readSource(run, "review", catalog, func() error {
		unreleasedAttempts = unreleasedReviewAttempts(review.proposals)
		for _, proposal := range review.proposals {
			addProposalPaths(paths, proposal.SnapshotJSON, proposal.State == "landed" || proposal.State == "rejected")
		}
		return review.err
	})
	s.readSource(run, "publications", catalog, func() error {
		for _, item := range published {
			if v := item.Version; v.Intent == "workspace" {
				identity := pathIdentity{repository: v.Repository, path: v.Path}
				if s.worktreeAttempts != nil && item.Task != "" && item.Attempt != "" {
					origin, err := s.worktreeAttempts.WorktreeOfAttempt(ctx, run, item.Task, item.Attempt)
					if err != nil {
						catalog.Issues = append(catalog.Issues, seam.RunArtifactIssue{Source: "publications", Identity: item.Publication, Code: "attempt_branch_unobserved"})
					} else if origin != nil && sameRepository(v.Repository, origin.Path) {
						// Only a publication from the attempt's own checkout may be read from
						// the attempt branch; one that named another repository keeps its own.
						identity.branchRepo, identity.branch, identity.branchPath = branchGitDir(origin), origin.Branch, origin.Path
						identity.branchPreferred = origin.AttemptTerminal && !unreleasedAttempts[item.Attempt]
					}
				}
				putPath(paths, canonicalLocationID(v.Repository, "workspace", v.Path)+"\x00"+v.Path, identity)
			}
		}
		return publishedErr
	})
	// Released or proposal-less terminal work (and work whose checkout is gone)
	// is read only from its branch: no git status and no file read touches the
	// checkout, which cleanup may be deleting.
	fromBranch := map[string]bool{}
	byRepository := map[string][]string{}
	for key, item := range paths {
		if readsBranchOnly(item) {
			fromBranch[key] = true
			continue
		}
		byRepository[item.repository] = append(byRepository[item.repository], item.path)
	}
	repositories := make([]string, 0, len(byRepository))
	for repository := range byRepository {
		repositories = append(repositories, repository)
	}
	sort.Strings(repositories)
	changed := make(map[string]map[string]bool, len(repositories))
	failed := make(map[string]error)
	started := time.Now()
	for _, repository := range repositories {
		list := byRepository[repository]
		sort.Strings(list)
		found, runs, err := gitStatusChanges(ctx, repository, list)
		trace.gitRuns += runs
		s.stats.gitRuns.Add(int64(runs))
		if err != nil {
			failed[repository] = err
			continue
		}
		changed[repository] = found
	}
	trace.stage("git_status", started)
	started = time.Now()
	out := make(map[string]pathObservation, len(paths))
	for key, item := range paths {
		if fromBranch[key] {
			out[key] = observeBranchPath(ctx, item)
			continue
		}
		observation := pathObservation{Known: failed[item.repository] == nil, Changed: changed[item.repository][pathKey(item.path)]}
		if observation.Known {
			absolute := filepath.Join(item.repository, filepath.FromSlash(item.path))
			data, _, readErr := readFile(ctx, absolute)
			if readErr == nil {
				observation.Exists = true
				observation.Digest = digest(data)
			} else if errors.Is(readErr, os.ErrNotExist) {
				observation.Exists = false
			} else {
				observation.Known = false
			}
		}
		out[key] = observation
	}
	trace.stage("file_digest", started)
	trace.paths, trace.repositories = len(paths), len(repositories)
	return out
}

type pathIdentity struct {
	repository, path, branchRepo, branch, branchPath string
	branchPreferred                                  bool
}

func addProposalPaths(paths map[string]pathIdentity, raw string, released bool) {
	var proposal struct {
		TaskID    seam.OpaqueID `json:"task_id"`
		AttemptID seam.OpaqueID `json:"attempt_id"`
		Snapshot  struct {
			Repository string `json:"repository"`
			Files      []struct {
				Path string `json:"path"`
			} `json:"files"`
		} `json:"snapshot"`
		Worktree *seam.WorktreeOrigin `json:"worktree"`
		RunSet   *struct {
			Repositories []struct {
				LocationID string `json:"location_id"`
				Snapshot   struct {
					Repository string `json:"repository"`
				} `json:"snapshot"`
				Files []struct {
					Path string `json:"path"`
				} `json:"files"`
			} `json:"repositories"`
		} `json:"run_set"`
	}
	if json.Unmarshal([]byte(raw), &proposal) != nil {
		return
	}
	for _, f := range proposal.Snapshot.Files {
		if proposal.Snapshot.Repository != "" && f.Path != "" {
			item := pathIdentity{repository: proposal.Snapshot.Repository, path: f.Path, branchPreferred: released}
			if proposal.Worktree != nil && sameRepository(proposal.Snapshot.Repository, proposal.Worktree.Path) {
				item.branchRepo, item.branch, item.branchPath = branchGitDir(proposal.Worktree), proposal.Worktree.Branch, proposal.Worktree.Path
			}
			putPath(paths, canonicalLocationID(proposal.Snapshot.Repository, "workspace", f.Path)+"\x00"+f.Path, item)
		}
	}
	if proposal.RunSet != nil {
		for _, repo := range proposal.RunSet.Repositories {
			for _, f := range repo.Files {
				if repo.Snapshot.Repository != "" && f.Path != "" {
					putPath(paths, canonicalLocationID(repo.Snapshot.Repository, "workspace", f.Path)+"\x00"+f.Path, pathIdentity{repository: repo.Snapshot.Repository, path: f.Path})
				}
			}
		}
	}
}

func putPath(paths map[string]pathIdentity, key string, item pathIdentity) {
	if prior, exists := paths[key]; exists {
		if prior.branch != "" && !item.branchPreferred {
			item.branchRepo, item.branch, item.branchPath = prior.branchRepo, prior.branch, prior.branchPath
		}
		item.branchPreferred = item.branchPreferred || prior.branchPreferred
	}
	paths[key] = item
}

func unreleasedReviewAttempts(rows []ProposalRow) map[seam.OpaqueID]bool {
	type proposal struct {
		TaskID               seam.OpaqueID `json:"task_id"`
		AttemptID            seam.OpaqueID `json:"attempt_id"`
		SupersedesProposalID seam.OpaqueID `json:"supersedes_proposal_id"`
	}
	// Every proposal counts: a superseded one is still addressable by its ID and
	// still reads the checkout until it is landed or rejected itself.
	out := map[seam.OpaqueID]bool{}
	for _, row := range rows {
		var parsed proposal
		_ = json.Unmarshal([]byte(row.SnapshotJSON), &parsed)
		if row.State != "landed" && row.State != "rejected" {
			out[parsed.AttemptID] = true
		}
	}
	return out
}

// readsBranchOnly reports that an observation must come from branch objects
// alone: the work is released (branchPreferred) or its checkout no longer
// exists. The stat only asks whether the folder is there; it reads nothing in it.
func readsBranchOnly(item pathIdentity) bool {
	if item.branch == "" || item.branchRepo == "" || item.branchPath == "" {
		return false
	}
	if item.branchPreferred {
		return true
	}
	_, err := os.Stat(item.branchPath)
	return errors.Is(err, os.ErrNotExist)
}

// sameRepository compares two repository paths the way canonicalLocationID does.
func sameRepository(a, b string) bool {
	return canonicalLocationID(a, "workspace", "") == canonicalLocationID(b, "workspace", "")
}
