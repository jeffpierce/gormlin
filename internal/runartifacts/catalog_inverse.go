package runartifacts

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func proposalInverseRefs(ctx context.Context, tx *ledger.WriteTx, proposal seam.OpaqueID, repository, location, snapshotDigest string, revision int64) []seam.RunArtifactSourceRef {
	var task, raw, created string
	err := tx.QueryRow(ctx, `SELECT task_id,receipt_json,created_at FROM review_actions WHERE proposal_id=? AND action IN('revert','reconcile_revert','repair_revert') AND receipt_json<>'' ORDER BY created_at DESC,task_id DESC LIMIT 1`, string(proposal)).Scan(&task, &raw, &created)
	if err != nil {
		return nil
	}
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
