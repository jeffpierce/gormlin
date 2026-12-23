package runartifacts

import (
	"context"
	"errors"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type retainedImage struct {
	Exists  bool   `json:"exists"`
	SHA256  string `json:"sha256"`
	Content []byte `json:"content"`
	Blob    string `json:"blob"`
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

func (s *Store) reviewVersionObject(ctx context.Context, snapshotID seam.OpaqueID, action *seam.RunArtifactAction) (objects.Ref, error) {
	if action == nil || action.ProposalID == "" || action.Digest == "" || action.Path == "" || action.LocationID == "" {
		return objects.Ref{}, errUnretained
	}
	snap, ok := s.mem.snapshotByID(snapshotID)
	if !ok {
		return objects.Ref{}, errUnretained
	}
	row, err := s.sources.ReviewProposalFile(ctx, action.ProposalID, string(snap.Principal), snap.Snapshot.RunID, action.Path)
	if err != nil {
		return objects.Ref{}, err
	}
	raw, revision := row.SnapshotJSON, row.Revision
	var proposal retainedReview
	if err = decodeRetainedProposal(raw, action.ProposalID, &proposal); err != nil {
		return objects.Ref{}, err
	}
	// Opening shows the proposal's file as it is now (gormlin:154 S4-21); a
	// moved revision or digest is logged, and apply-time checks stay in review.
	digestNow := proposal.Snapshot.Digest
	if proposal.RunSet != nil {
		digestNow = proposal.RunSet.Digest
	}
	if action.Revision != revision || action.Digest != digestNow {
		s.log.InfoContext(ctx, "run artifact review version moved", "receipt", true, "run_id", snap.Snapshot.RunID, "proposal_id", action.ProposalID, "path", action.Path,
			"requested_revision", action.Revision, "revision", revision, "requested_digest", action.Digest, "digest", digestNow, "decision", "snapshot_moved")
	}
	var repository string
	var files []retainedFile
	if proposal.RunSet != nil {
		for _, item := range proposal.RunSet.Repositories {
			if item.LocationID == action.LocationID && canonicalLocationID(item.Snapshot.Repository, "workspace", action.Path) == action.LocationID {
				repository, files = item.Snapshot.Repository, item.Snapshot.Files
				break
			}
		}
	} else if canonicalLocationID(proposal.Snapshot.Repository, "workspace", action.Path) == action.LocationID {
		repository, files = proposal.Snapshot.Repository, proposal.Snapshot.Files
	}
	if repository == "" {
		return objects.Ref{}, errUnretained
	}
	for _, file := range files {
		if file.Path != action.Path {
			continue
		}
		if !file.After.Exists {
			return objects.Ref{}, artifactError("review_version_deleted", "The exact retained proposal version deletes this path and has no file contents to open.")
		}
		if file.After.Blob != "" { // the change left this content in Git (review.FileImage)
			content, err := review.FileImage{SHA256: file.After.SHA256, Blob: file.After.Blob}.Bytes(ctx, repository)
			if err != nil {
				return objects.Ref{}, artifactError("review_version_unavailable", "This file is too large to be kept with the change, and its repository no longer has it.")
			}
			file.After.Content = content
		}
		if file.After.SHA256 == "" || digest(file.After.Content) != file.After.SHA256 {
			return objects.Ref{}, artifactError("review_version_digest", "The exact retained proposal bytes do not match their recorded digest.")
		}
		return s.objects.Put(ctx, file.After.Content, mediaTypeForPath(file.Path))
	}
	return objects.Ref{}, errors.New("run artifacts: exact retained review file is unavailable")
}
