package runartifacts

import (
	"context"
	"database/sql"
	"errors"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedImage struct {
	Exists  bool   `json:"exists"`
	SHA256  string `json:"sha256"`
	Content []byte `json:"content"`
}

type retainedFile struct {
	Path  string        `json:"path"`
	After retainedImage `json:"after"`
}

type retainedReview struct {
	Snapshot struct {
		Repository string         `json:"repository"`
		Digest     string         `json:"digest"`
		Files      []retainedFile `json:"files"`
	} `json:"snapshot"`
	RunSet *struct {
		Digest       string `json:"digest"`
		Repositories []struct {
			LocationID string `json:"location_id"`
			Snapshot   struct {
				Repository string         `json:"repository"`
				Files      []retainedFile `json:"files"`
			} `json:"snapshot"`
		} `json:"repositories"`
	} `json:"run_set"`
}

func (s *Store) reviewVersionObject(ctx context.Context, tx artifactQueryer, snapshotID seam.OpaqueID, action *seam.RunArtifactAction) (objects.Ref, error) {
	if action == nil || action.ProposalID == "" || action.Digest == "" || action.Path == "" || action.LocationID == "" {
		return objects.Ref{}, sql.ErrNoRows
	}
	var owner string
	if err := tx.QueryRow(ctx, `SELECT principal_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=?`, string(snapshotID)).Scan(&owner); err != nil {
		return objects.Ref{}, err
	}
	var raw string
	var revision int64
	err := tx.QueryRow(ctx, `SELECT snapshot_json,revision FROM review_proposals WHERE proposal_id=? AND principal_id=? AND run_id=(SELECT run_id FROM run_artifact_catalog_snapshots WHERE snapshot_id=?)`, string(action.ProposalID), owner, string(snapshotID)).Scan(&raw, &revision)
	if err != nil {
		return objects.Ref{}, err
	}
	if action.Revision != revision {
		return objects.Ref{}, artifactError("review_version_stale", "The retained proposal version no longer matches this exact artifact action.")
	}
	var proposal retainedReview
	if err = jsonUnmarshalBounded(raw, &proposal); err != nil {
		return objects.Ref{}, artifactError("review_version_corrupt", "The retained proposal version is invalid.")
	}
	var repository string
	var files []retainedFile
	if proposal.RunSet != nil {
		if proposal.RunSet.Digest != action.Digest {
			return objects.Ref{}, artifactError("review_version_digest", "The retained whole-run proposal digest changed.")
		}
		for _, item := range proposal.RunSet.Repositories {
			if item.LocationID == action.LocationID && canonicalLocationID(item.Snapshot.Repository, "workspace", action.Path) == action.LocationID {
				repository, files = item.Snapshot.Repository, item.Snapshot.Files
				break
			}
		}
	} else if proposal.Snapshot.Digest == action.Digest && canonicalLocationID(proposal.Snapshot.Repository, "workspace", action.Path) == action.LocationID {
		repository, files = proposal.Snapshot.Repository, proposal.Snapshot.Files
	}
	if repository == "" {
		return objects.Ref{}, sql.ErrNoRows
	}
	for _, file := range files {
		if file.Path != action.Path {
			continue
		}
		if !file.After.Exists {
			return objects.Ref{}, artifactError("review_version_deleted", "The exact retained proposal version deletes this path and has no file contents to open.")
		}
		if file.After.SHA256 == "" || digest(file.After.Content) != file.After.SHA256 {
			return objects.Ref{}, artifactError("review_version_digest", "The exact retained proposal bytes do not match their recorded digest.")
		}
		return s.objects.Put(ctx, file.After.Content, mediaTypeForPath(file.Path))
	}
	return objects.Ref{}, errors.New("run artifacts: exact retained review file is unavailable")
}
