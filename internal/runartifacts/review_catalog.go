package runartifacts

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/dag"
	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type queryer interface {
	QueryRow(context.Context, string, ...any) *sql.Row
	Query(context.Context, string, ...any) (*sql.Rows, error)
}

func (s *Store) ResolveRunReviewSet(ctx context.Context, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	tx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.RunReviewSetSource{}, err
	}
	defer tx.Close()
	if s.endpoints != nil {
		if err = s.endpoints.ValidateEndpointReadTx(ctx, tx, endpoint); err != nil {
			return seam.RunReviewSetSource{}, err
		}
	}
	return s.resolveRunReviewSetTx(ctx, tx, endpoint, ref)
}

func (s *Store) ValidateRunReviewSetTx(ctx context.Context, tx *ledger.WriteTx, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	if tx == nil || s == nil || s.ledger == nil || !tx.BelongsTo(s.ledger) {
		return seam.RunReviewSetSource{}, artifactError("review_set_transaction", "The run review set writer is unavailable.")
	}
	if s.endpoints != nil {
		if err := s.endpoints.ValidateEndpointTx(ctx, tx, endpoint); err != nil {
			return seam.RunReviewSetSource{}, err
		}
	}
	return s.resolveRunReviewSetTx(ctx, tx, endpoint, ref)
}

func (s *Store) resolveRunReviewSetTx(ctx context.Context, q queryer, endpoint seam.SurfaceEndpoint, ref seam.RunReviewSetRef) (seam.RunReviewSetSource, error) {
	out := seam.RunReviewSetSource{Reference: ref, PrincipalID: endpoint.PrincipalID, Repositories: []seam.RunReviewRepositorySource{}}
	var principal, observed, setState, sourceID, sourceDigest, parent, standing, head, bindingRaw string
	var revision, generation int64
	var uncommittedCount sql.NullInt64
	err := q.QueryRow(ctx, `SELECT c.principal_id,c.observed_at,c.source_set_state,c.source_set_id,c.source_set_digest,c.uncommitted_count,c.catalog_revision,r.parent_conversation_id,r.parent_standing_agent_id,r.parent_head_id,r.parent_generation,r.parent_binding_json
	 FROM run_artifact_catalog_snapshots c JOIN dag_runs r ON r.run_id=c.run_id WHERE c.snapshot_id=? AND c.run_id=?`, string(ref.SnapshotID), string(ref.RunID)).Scan(&principal, &observed, &setState, &sourceID, &sourceDigest, &uncommittedCount, &revision, &parent, &standing, &head, &generation, &bindingRaw)
	if err != nil {
		return out, err
	}
	if principal != string(endpoint.PrincipalID) || setState != "available" || !uncommittedCount.Valid || uncommittedCount.Int64 <= 0 || sourceID != string(ref.SourceSetID) || sourceDigest == "" || sourceDigest != ref.Digest || revision != ref.CatalogRevision {
		return out, artifactError("review_set_stale", "The exact complete catalog source set is unavailable or changed.")
	}
	out.Parent = seam.ConversationCoordinate{ConversationID: seam.OpaqueID(parent), StandingAgentID: seam.OpaqueID(standing), HeadID: seam.OpaqueID(head), Generation: int(generation)}
	if out.Binding, out.RouteModel, err = dag.DecodeRunSelection(bindingRaw); err != nil {
		return out, artifactError("review_set_binding", "The retained run parent binding is malformed.")
	}
	rows, err := q.Query(ctx, `SELECT entry_json FROM run_artifact_catalog_files WHERE snapshot_id=? ORDER BY ordinal`, string(ref.SnapshotID))
	if err != nil {
		return out, err
	}
	byLocation := map[string]int{}
	for rows.Next() {
		var raw string
		var file seam.RunArtifactFile
		if err = rows.Scan(&raw); err != nil {
			rows.Close()
			return out, err
		}
		if json.Unmarshal([]byte(raw), &file) != nil {
			rows.Close()
			return out, artifactError("review_set_snapshot", "The retained catalog source entry is invalid.")
		}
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
			digest, digestErr := s.reviewSourceDigest(ctx, q, principal, ref.RunID, file.Repository, file.LocationID, file.Path, source)
			if digestErr != nil {
				if errors.Is(digestErr, sql.ErrNoRows) {
					continue
				}
				rows.Close()
				return out, digestErr
			}
			entry.Sources = append(entry.Sources, seam.RunReviewSourceReference{RunArtifactSourceRef: source, Digest: digest})
		}
		if len(entry.Sources) > 0 {
			out.Repositories[idx].Files = append(out.Repositories[idx].Files, entry)
		}
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if len(out.Repositories) == 0 {
		return out, artifactError("review_set_empty", "The exact snapshot has no complete uncommitted repository source set.")
	}
	return out, nil
}

func (s *Store) reviewSourceDigest(ctx context.Context, q queryer, principal string, run seam.OpaqueID, repository, location, path string, source seam.RunArtifactSourceRef) (string, error) {
	if source.SourceKind == "review_proposal" {
		var raw string
		if err := q.QueryRow(ctx, `SELECT snapshot_json FROM review_proposals WHERE proposal_id=? AND principal_id=? AND run_id=?`, string(source.SourceID), principal, string(run)).Scan(&raw); err != nil {
			return "", err
		}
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
	var digest string
	err := q.QueryRow(ctx, `SELECT v.object_digest FROM run_artifact_file_versions v JOIN run_artifact_publications p ON p.publication_id=v.publication_id WHERE p.principal_id=? AND p.run_id=? AND v.version_id=?`, principal, string(run), string(source.SourceID)).Scan(&digest)
	return digest, err
}

func sameArtifactSource(left, right seam.RunArtifactSourceRef) bool {
	return left.SourceID == right.SourceID && left.SourceKind == right.SourceKind && left.Publication == right.Publication && left.TaskID == right.TaskID && left.AttemptID == right.AttemptID && left.Revision == right.Revision
}
