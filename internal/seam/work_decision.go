package seam

import "time"

const WorkAdmissionDecisionSchema = "gormlin.work.admission-decision.v1"

// WorkAdmissionDecision is an immutable pre-provider observation, not a
// provider invocation or a synthetic assistant completion.
type WorkAdmissionDecision struct {
	SchemaVersion string              `json:"schema_version"`
	DecisionID    OpaqueID            `json:"decision_id"`
	ReceiptID     OpaqueID            `json:"receipt_id"`
	WorkOriginID  OpaqueID            `json:"work_origin_id"`
	Command       WorkDispatchCommand `json:"command"`
	RequestDigest string              `json:"request_digest"`
	Observation   Accepted            `json:"observation"`
	Outcome       Outcome             `json:"outcome"`
	CreatedAt     time.Time           `json:"created_at"`
}
