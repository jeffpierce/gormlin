package runartifacts

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func proposalInverseRefs(ctx context.Context, sources RunSources, proposal seam.OpaqueID, repository, location, snapshotDigest string, revision int64) []seam.RunArtifactSourceRef {
	row, found, err := sources.LatestReviewAction(ctx, proposal, "revert", "reconcile_revert", "repair_revert")
	if err != nil || !found {
		return nil
	}
	task, raw, created := row.TaskID, row.ReceiptJSON, row.CreatedAt.UTC().Format(time.RFC3339Nano)
	var receipt struct {
		SchemaVersion string `json:"schema_version"`
		Repositories  []struct {
			LocationID     string `json:"location_id"`
			Repository     string `json:"repository"`
			SnapshotDigest string `json:"snapshot_digest"`
			Revert         *struct {
				OriginalCommit string `json:"original_commit"`
			} `json:"revert"`
		} `json:"repositories"`
	}
	if jsonUnmarshalBounded(raw, &receipt) != nil || receipt.SchemaVersion != "gormlin.review.run-effects.v1" {
		return nil
	}
	for _, result := range receipt.Repositories {
		if result.LocationID == location && result.Repository == repository && result.SnapshotDigest == snapshotDigest && result.Revert != nil && result.Revert.OriginalCommit != "" {
			ref := sourceRef(seam.OpaqueID(task), "review_revert_action", proposal, seam.OpaqueID(task), "", revision, created)
			return []seam.RunArtifactSourceRef{ref}
		}
	}
	return nil
}
