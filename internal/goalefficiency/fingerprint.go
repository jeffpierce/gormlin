package goalefficiency

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func fingerprint(chain []seam.GoalEfficiencyAcceptanceEvent, r seam.GoalEfficiencyRubricVersion, snapshots []seam.GoalAccountingSnapshot) string {
	ids := make([]string, 0, len(snapshots))
	for _, s := range snapshots {
		ids = append(ids, string(s.SnapshotID)+":"+s.EvidenceFingerprint)
	}
	type accepted struct {
		ID       seam.OpaqueID `json:"acceptance_id"`
		GoalID   seam.OpaqueID `json:"goal_id"`
		Revision uint64        `json:"goal_revision"`
		Digest   string        `json:"spec_digest"`
		Receipt  seam.OpaqueID `json:"completion_receipt_id"`
	}
	lineage := make([]accepted, 0, len(chain))
	for _, item := range chain {
		lineage = append(lineage, accepted{item.AcceptanceID, item.GoalID, item.GoalRevision, item.SpecDigest, item.CompletionReceiptID})
	}
	b, _ := json.Marshal(struct {
		Lineage       []accepted    `json:"lineage"`
		RubricID      seam.OpaqueID `json:"rubric_id"`
		RubricVersion uint64        `json:"rubric_version"`
		Snapshots     []string      `json:"snapshots"`
	}{lineage, r.RubricID, r.Version, ids})
	d := sha256.Sum256(b)
	return hex.EncodeToString(d[:])
}
