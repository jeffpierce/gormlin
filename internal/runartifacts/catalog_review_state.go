package runartifacts

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/ledger"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func digestString(value string) string { return digest([]byte(value)) }

func reviewFileChanged(file seam.ReviewFile) bool {
	return file.Disposition != "unchanged" && (file.BeforeSHA256 != file.AfterSHA256 || file.BeforeMode != file.AfterMode || file.Disposition == "added" || file.Disposition == "deleted")
}

func proposalDiffMatches(observations map[string]pathObservation, repository, path, afterSHA, disposition string) bool {
	observation, ok := observations[canonicalLocationID(repository, "workspace", path)+"\x00"+path]
	if !ok || !observation.Known {
		return false
	}
	if disposition == "delete" || disposition == "deleted" || disposition == "remove" {
		return !observation.Exists
	}
	return observation.Exists && afterSHA != "" && observation.Digest == afterSHA
}

func proposalFileState(ctx context.Context, tx *ledger.WriteTx, proposal seam.OpaqueID, state, repository, location, snapshotDigest, reviewDigest, path string, changedInSnapshot bool, observations map[string]pathObservation, out *catalogSnapshot) (seam.RunArtifactGroup, string, string, *seam.RunArtifactSourceRef) {
	observation, observed := observations[canonicalLocationID(repository, "workspace", path)+"\x00"+path]
	if state == "proposed" {
		if !observed || !observation.Known {
			out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Identity: proposal, Code: "current_state_unobserved"})
			return "", "", "", nil
		}
		if observation.Changed {
			return seam.RunArtifactUncommitted, "uncommitted", "", nil
		}
		return "", "", "", nil
	}
	if !observed || !observation.Known {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Identity: proposal, Code: "current_state_unobserved"})
		return "", "", "", nil
	}
	if observation.Changed {
		return seam.RunArtifactUncommitted, "uncommitted", "", nil
	}
	if !changedInSnapshot {
		return "", "", "", nil
	}
	// Requesting changes is a recorded review decision, not an attempted
	// landing. Its lack of an effect receipt says nothing about file membership.
	if state == "changes_requested" {
		return "", "", "", nil
	}
	var raw, actionTask, actionCreated, action, actionState string
	err := tx.QueryRow(ctx, `SELECT task_id,action,state,receipt_json,created_at FROM review_actions WHERE proposal_id=? AND action IN('approve','reconcile','repair_index') AND receipt_json<>'' ORDER BY created_at DESC,task_id DESC LIMIT 1`, string(proposal)).Scan(&actionTask, &action, &actionState, &raw, &actionCreated)
	if err != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Identity: proposal, Code: "landing_receipt_unavailable"})
		return "", "", "", nil
	}
	var receipt struct {
		SchemaVersion string `json:"schema_version"`
		ReviewDigest  string `json:"review_digest"`
		Commit        string `json:"commit"`
		Repositories  []struct {
			LocationID     string `json:"location_id"`
			Repository     string `json:"repository"`
			SnapshotDigest string `json:"snapshot_digest"`
			State          string `json:"state"`
			Landing        struct {
				Commit string `json:"commit"`
			} `json:"landing"`
		} `json:"repositories"`
	}
	if json.Unmarshal([]byte(raw), &receipt) != nil {
		out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Identity: proposal, Code: "landing_receipt_unavailable"})
		return "", "", "", nil
	}
	commit := ""
	if receipt.SchemaVersion == "gormlin.review.run-effects.v1" && receipt.ReviewDigest == reviewDigest {
		for _, result := range receipt.Repositories {
			if result.LocationID == location && result.Repository == repository && result.SnapshotDigest == snapshotDigest && result.State == "completed" {
				commit = result.Landing.Commit
				break
			}
		}
	} else if receipt.SchemaVersion == "" && actionState == "completed" && state == "landed" {
		// Single-repository review actions retain the original LandingReceipt
		// shape; whole-run actions use the repository vector above.
		commit = receipt.Commit
	}
	if commit != "" {
		actionRef := sourceRef(seam.OpaqueID(actionTask), "review_action", proposal, seam.OpaqueID(actionTask), "", 0, actionCreated)
		return seam.RunArtifactCommitted, "committed", commit, &actionRef
	}
	out.Issues = append(out.Issues, seam.RunArtifactIssue{Source: "review", Identity: proposal, Code: "repository_landing_unavailable"})
	return "", "", "", nil
}
