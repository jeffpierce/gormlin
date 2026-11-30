package runartifacts

import (
	"context"
	"encoding/json"
	"time"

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

func proposalFileState(ctx context.Context, review *runReview, proposal seam.OpaqueID, state, repository, location, snapshotDigest, reviewDigest, path string, changedInSnapshot bool, observations map[string]pathObservation, out *catalogSnapshot) (seam.RunArtifactGroup, string, string, *seam.RunArtifactSourceRef) {
	observation, observed := observations[canonicalLocationID(repository, "workspace", path)+"\x00"+path]
	if (state == "landed" || state == "rejected") && observed && observation.Known && observation.BranchCommit != "" && changedInSnapshot {
		return seam.RunArtifactCommitted, "committed", observation.BranchCommit, nil
	}
	if state == "proposed" {
		if observed && observation.Known && observation.BranchCommit != "" {
			if !changedInSnapshot {
				return "", "", "", nil
			}
			return seam.RunArtifactCommitted, "committed", observation.BranchCommit, nil
		}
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
	row, found, err := review.latest(ctx, proposal, "approve", "reconcile", "repair_index")
	raw, actionTask, actionCreated, actionState := row.ReceiptJSON, row.TaskID, row.CreatedAt.UTC().Format(time.RFC3339Nano), row.State
	if err != nil || !found {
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
