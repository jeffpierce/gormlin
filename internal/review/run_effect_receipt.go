package review

import (
	"encoding/json"
	"errors"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const runEffectSchema = "gormlin.review.run-effects.v1"

// The existing action journal owns the complete vector. Each exact pre-ref
// receipt is retained here before that repository's ref can move.
type RunEffectReceipt struct {
	SchemaVersion string                `json:"schema_version"`
	ReviewDigest  string                `json:"review_digest"`
	Repositories  []RunRepositoryEffect `json:"repositories"`
}

type RunRepositoryEffect struct {
	LocationID     string         `json:"location_id"`
	Repository     string         `json:"repository"`
	SnapshotDigest string         `json:"snapshot_digest"`
	State          string         `json:"state"`
	Landing        LandingReceipt `json:"landing"`
	Revert         *RevertReceipt `json:"revert,omitempty"`
	Reason         string         `json:"reason,omitempty"`
}

func newRunEffects(proposal Proposal) RunEffectReceipt {
	out := RunEffectReceipt{SchemaVersion: runEffectSchema, ReviewDigest: proposal.reviewDigest()}
	for _, repository := range proposal.RunSet.Repositories {
		out.Repositories = append(out.Repositories, RunRepositoryEffect{LocationID: repository.LocationID,
			Repository: repository.Snapshot.Repository, SnapshotDigest: repository.Snapshot.Digest, State: "pending"})
	}
	return out
}

func (r RunEffectReceipt) verify(proposal Proposal) error {
	if proposal.RunSet == nil || r.SchemaVersion != runEffectSchema || r.ReviewDigest != proposal.reviewDigest() || len(r.Repositories) != len(proposal.RunSet.Repositories) {
		return errors.New("review: whole-run effect receipt differs from its approved capture")
	}
	for i, item := range r.Repositories {
		repository := proposal.RunSet.Repositories[i]
		if item.LocationID != repository.LocationID || item.Repository != repository.Snapshot.Repository || item.SnapshotDigest != repository.Snapshot.Digest {
			return errors.New("review: repository effect has a different location, repository, or snapshot")
		}
		switch item.State {
		case "pending", "running", "ref_pending", "completed", "failed", "interrupted", "not_applied":
		default:
			return errors.New("review: unknown repository effect state")
		}
		if item.Revert != nil && (item.Revert.Snapshot.Repository != item.Repository || item.Revert.OriginalCommit == "" || item.Revert.OriginalCommit != item.Landing.Commit || item.Revert.Snapshot.Verify() != nil) {
			return errors.New("review: repository inverse receipt is invalid")
		}
	}
	return nil
}

func decodeRunEffects(raw string, proposal Proposal) (RunEffectReceipt, error) {
	var out RunEffectReceipt
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return out, err
	}
	return out, out.verify(proposal)
}

func (r RunEffectReceipt) project() []seam.ReviewRepositoryResult {
	out := make([]seam.ReviewRepositoryResult, 0, len(r.Repositories))
	for _, item := range r.Repositories {
		entry := seam.ReviewRepositoryResult{LocationID: item.LocationID, Repository: item.Repository, SnapshotDigest: item.SnapshotDigest,
			State: seam.ReviewRepositoryState(item.State), Commit: item.Landing.Commit, Ref: item.Landing.Ref, IndexApplied: item.Landing.IndexApplied, Reason: item.Reason}
		if item.Revert != nil {
			entry.OriginalCommit, entry.WorkingApplied = item.Revert.OriginalCommit, item.Revert.WorkingApplied
			entry.Commit, entry.Ref, entry.IndexApplied = item.Revert.Commit, item.Revert.Ref, item.Revert.IndexApplied
		}
		out = append(out, entry)
	}
	return out
}

func runRepositoryProposal(proposal Proposal, index int) Proposal {
	proposal.Snapshot = proposal.RunSet.Repositories[index].Snapshot
	return proposal
}

func runEffectState(receipt RunEffectReceipt, reverting bool) (action, proposal string) {
	completed, absent, skipped, unresolved := 0, 0, 0, false
	for _, item := range receipt.Repositories {
		if item.State == "completed" {
			completed++
		}
		if item.State == "not_applied" {
			absent++
			if reverting && item.Revert == nil {
				skipped++
			}
		}
		if item.State == "interrupted" || item.State == "ref_pending" || item.State == "pending" || item.State == "running" {
			unresolved = true
		}
	}
	if completed+skipped == len(receipt.Repositories) {
		if reverting {
			return "completed", "reverted"
		}
		return "completed", "landed"
	}
	if absent == len(receipt.Repositories) {
		if reverting {
			if skipped > 0 {
				return "reconciled", "partially_landed"
			}
			return "reconciled", "landed"
		}
		return "reconciled", "proposed"
	}
	if completed > 0 {
		if reverting {
			return "partial", "partially_reverted"
		}
		return "partial", "partially_landed"
	}
	if reverting {
		if unresolved {
			return "interrupted", "revert_interrupted"
		}
		if skipped > 0 {
			return "failed", "partially_landed"
		}
		return "failed", "landed"
	}
	if unresolved {
		return "interrupted", "interrupted"
	}
	return "failed", "failed"
}
