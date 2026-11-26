package conversation

import "github.com/jeffpierce/gormlin/internal/seam"

const factInboxClaim = "inbox_claim_v1"

type inboxClaimFact struct {
	Phase     string             `json:"phase,omitempty"`
	ClaimID   seam.OpaqueID      `json:"claim_id"`
	Items     []seam.OpaqueID    `json:"item_ids"`
	Operation seam.OpaqueID      `json:"operation_id"`
	Boundary  seam.InboxBoundary `json:"boundary"`
	Sequence  uint64             `json:"sequence"`
}
