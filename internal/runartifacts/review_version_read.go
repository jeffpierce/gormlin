package runartifacts

import (
	"encoding/json"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/review"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxRetainedProposalBytes bounds the stored proposal JSON read back for an
// open. The write-time bound (review.MaxSnapshotBytes) counts raw before/after/
// index content only; the stored document carries that content base64-encoded
// (4/3) plus the diff lines (text of before+after) and JSON framing, so the
// serialized form of a proposal that passed capture can reach about 3x the raw
// bound. 4x leaves headroom and still refuses an unbounded row.
const maxRetainedProposalBytes = 4 * review.MaxSnapshotBytes

// decodeRetainedProposal parses the stored proposal. An over-bound document is
// reported as over-bound with its size; a document that does not parse is
// reported corrupt, and the parse cause is logged rather than dropped.
func decodeRetainedProposal(raw string, proposalID seam.OpaqueID, out *retainedReview) error {
	if len(raw) > maxRetainedProposalBytes {
		slog.Warn("retained proposal over read bound", "module", "jobs", "component", "run_artifacts",
			"proposal_id", proposalID, "bytes", len(raw), "limit", maxRetainedProposalBytes, "decision", "review_version_oversize")
		return artifactError("review_version_oversize", fmt.Sprintf(
			"The retained proposal version is %d bytes, over the %d byte limit for opening a retained version.", len(raw), maxRetainedProposalBytes))
	}
	if err := json.Unmarshal([]byte(raw), out); err != nil {
		slog.Warn("retained proposal does not parse", "module", "jobs", "component", "run_artifacts",
			"proposal_id", proposalID, "bytes", len(raw), "decision", "review_version_corrupt", "err", err)
		return artifactError("review_version_corrupt", "The retained proposal version is invalid.")
	}
	return nil
}
