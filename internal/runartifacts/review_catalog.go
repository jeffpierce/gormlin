package runartifacts

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) ResolveRunReviewSet(ctx context.Context, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointReadTx(ctx, nil, endpoint); err != nil {
			return seam.RunReviewSetSource{}, err
		}
	}
	return s.resolveRunReviewSet(ctx, endpoint, ref)
}

// ValidateRunReviewSetTx resolves the same set for a writer; the transaction
// is not used.
func (s *Store) ValidateRunReviewSetTx(ctx context.Context, _ *ledger.WriteTx, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	if s == nil || s.mem == nil {
		return seam.RunReviewSetSource{}, artifactError("review_set_transaction", "The run review set writer is unavailable.")
	}
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointTx(ctx, nil, endpoint); err != nil {
			return seam.RunReviewSetSource{}, err
		}
	}
	return s.resolveRunReviewSet(ctx, endpoint, ref)
}

func (s *Store) resolveRunReviewSet(ctx context.Context, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	out := seam.RunReviewSetSource{Reference: ref, PrincipalID: endpoint.PrincipalID, Repositories: []seam.RunReviewRepositorySource{}}
	snap, ok := s.mem.snapshot(ref.SnapshotID, ref.RunID)
	if !ok {
		return out, artifactError("review_set_stale", "The exact catalog snapshot is no longer available; query the run again.")
	}
	run, err := s.sources.ReadRun(ctx, ref.RunID)
	if err != nil {
		return out, err
	}
	c := snap.Snapshot
	setAvailable := c.UncommittedCount != nil && *c.UncommittedCount > 0 && c.SourceSetID != ""
	if string(snap.Principal) != string(endpoint.PrincipalID) || !setAvailable || c.SourceSetID != ref.SourceSetID || c.SourceSetDigest == "" || c.SourceSetDigest != ref.Digest || c.Revision != ref.CatalogRevision {
		return out, artifactError("review_set_stale", "The exact complete catalog source set is unavailable or changed.")
	}
	principal := string(snap.Principal)
	out.Parent = seam.ConversationCoordinate{ConversationID: seam.OpaqueID(run.ParentConversationID), StandingAgentID: seam.OpaqueID(run.ParentStandingAgentID), HeadID: seam.OpaqueID(run.ParentHeadID), Generation: int(run.ParentGeneration)}
	if out.Binding, out.RouteModel, err = dag.DecodeRunSelection(run.ParentBindingJSON); err != nil {
		return out, artifactError("review_set_binding", "The retained run parent binding is malformed.")
	}
	byLocation := map[string]int{}
	for _, file := range c.Files {
		if file.Group != seam.RunArtifactUncommitted || file.Repository == "" {
			continue
		}
		idx, ok := byLocation[file.LocationID]
		if !ok {
			out.Repositories = append(out.Repositories, seam.RunReviewRepositorySource{LocationID: file.LocationID, Repository: file.Repository, Files: []seam.RunReviewFileSource{}})
			idx = len(out.Repositories) - 1
			byLocation[file.LocationID] = idx
		}
		entry := seam.RunReviewFileSource{ArtifactID: file.ArtifactID, Path: file.Path, Sources: []seam.RunReviewSourceReference{}}
		for _, source := range file.Sources {
			digest, digestErr := s.reviewSourceDigest(ctx, principal, ref.RunID, file.Repository, file.LocationID, file.Path, source)
			if digestErr != nil {
				if errors.Is(digestErr, errUnretained) {
					continue
				}
				return out, digestErr
			}
			entry.Sources = append(entry.Sources, seam.RunReviewSourceReference{RunArtifactSourceRef: source, Digest: digest})
		}
		if len(entry.Sources) > 0 {
			out.Repositories[idx].Files = append(out.Repositories[idx].Files, entry)
		}
	}
	if len(out.Repositories) == 0 {
		return out, artifactError("review_set_empty", "The exact snapshot has no complete uncommitted repository source set.")
	}
	return out, nil
}

func (s *Store) reviewSourceDigest(ctx context.Context, principal string, run seam.OpaqueID, repository, location, path string, source seam.RunArtifactSourceRef) (string, error) {
	if source.SourceKind == "review_proposal" {
		row, err := s.sources.ReviewProposal(ctx, source.SourceID, principal, run)
		if err != nil {
			return "", err
		}
		raw := row.SnapshotJSON
		var proposal struct {
			Snapshot struct {
				Repository string `json:"repository"`
				Files      []struct {
					Path  string `json:"path"`
					After struct {
						SHA256 string `json:"sha256"`
					} `json:"after"`
				} `json:"files"`
			} `json:"snapshot"`
			RunSet *struct {
				Repositories []struct {
					LocationID string `json:"location_id"`
					Snapshot   struct {
						Repository string `json:"repository"`
					} `json:"snapshot"`
					Files []seam.RunReviewFileSource `json:"files"`
				} `json:"repositories"`
			} `json:"run_set"`
		}
		if json.Unmarshal([]byte(raw), &proposal) != nil {
			return "", artifactError("review_source_corrupt", "A retained worker proposal source is invalid.")
		}
		if proposal.RunSet != nil {
			for _, repo := range proposal.RunSet.Repositories {
				if repo.LocationID != location || repo.Snapshot.Repository != repository || canonicalLocationID(repository, "workspace", path) != location {
					continue
				}
				for _, file := range repo.Files {
					if file.Path != path {
						continue
					}
					for _, ref := range file.Sources {
						if sameArtifactSource(ref.RunArtifactSourceRef, source) {
							return ref.Digest, nil
						}
					}
				}
			}
			return "", artifactError("review_source_missing", "The exact aggregate proposal source and repository member are unavailable.")
		}
		if proposal.Snapshot.Repository != repository || canonicalLocationID(repository, "workspace", path) != location {
			return "", artifactError("review_source_missing", "The exact retained proposal repository is unavailable.")
		}
		for _, f := range proposal.Snapshot.Files {
			if f.Path == path && len(f.After.SHA256) == 64 {
				return f.After.SHA256, nil
			}
		}
		return "", artifactError("review_source_missing", "The exact retained proposal file source is unavailable.")
	}
	version, ok := s.mem.version(seam.OpaqueID(principal), run, source.SourceID)
	if !ok {
		return "", errUnretained
	}
	return version.Digest, nil
}

func sameArtifactSource(left, right seam.RunArtifactSourceRef) bool {
	return left.SourceID == right.SourceID && left.SourceKind == right.SourceKind && left.Publication == right.Publication && left.TaskID == right.TaskID && left.AttemptID == right.AttemptID && left.Revision == right.Revision
}
