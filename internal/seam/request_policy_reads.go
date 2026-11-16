package seam

import (
	"context"
	"time"
)

// A query with a Period names a saved recurring rule's whole window; the
// reader measures the period containing its read time (InPeriod).
type RequestPolicyQuery struct {
	Scope       RequestLimitScope `json:"scope"`
	WindowStart time.Time         `json:"window_start"`
	WindowEnd   time.Time         `json:"window_end"`
	Period      string            `json:"period,omitempty"`
}

type RequestPolicySummary struct {
	RequestPolicyQuery
	AsOf           time.Time `json:"as_of"`
	Occupied       int64     `json:"occupied"`
	PossibleEffect int64     `json:"possible_effect"`
	Reserved       int64     `json:"reserved"`
	Held           int64     `json:"held"`
	Released       int64     `json:"released"`
	Completeness   string    `json:"completeness"`
	Reason         string    `json:"reason"`
}

type RequestPolicyReader interface {
	PolicySummary(context.Context, RequestPolicyQuery) (RequestPolicySummary, error)
}

type RequestPolicyDecision struct {
	DecisionID     OpaqueID          `json:"decision_id"`
	AttemptID      OpaqueID          `json:"attempt_id"`
	ConfigRevision ConfigRevision    `json:"config_revision"`
	PolicyID       string            `json:"policy_id"`
	Outcome        string            `json:"outcome"`
	OccupiedBefore int64             `json:"occupied_before"`
	Rule           *RequestLimitRule `json:"rule,omitempty"`
	CreatedAt      time.Time         `json:"created_at"`
}
