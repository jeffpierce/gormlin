package seam

import (
	"context"
	"time"
)

const CodeMoneyLimit Code = "ERR-MONEY-LIMIT"

const SchemaMoneyPolicySummary = "gormlin.money_policy.summary.v1"

// Money amounts stay exact finite-decimal text. This estimates metered API
// work; subscription equivalence, local elapsed time and actual bills differ.
type MoneyLimitRule struct {
	PolicyID    string            `json:"policy_id"`
	Scope       RequestLimitScope `json:"scope"`
	Enabled     bool              `json:"enabled"`
	LimitAmount string            `json:"limit_amount"`
	Currency    string            `json:"currency"`
	WindowStart time.Time         `json:"window_start"`
	WindowEnd   time.Time         `json:"window_end"`
	// Period: as on RequestLimitRule.
	Period         string `json:"period,omitempty"`
	InactiveReason string `json:"inactive_reason,omitempty"`
}

type MoneyPolicyQuery struct {
	RequestPolicyQuery
	Currency string `json:"currency"`
}

type MoneyPolicyGap struct {
	Reason           string     `json:"reason"`
	AttemptCount     int        `json:"attempt_count"`
	SampleAttemptIDs []OpaqueID `json:"sample_attempt_ids"`
}

type MoneyPolicyEstimateReference struct {
	AttemptID              OpaqueID `json:"attempt_id"`
	EstimateID             OpaqueID `json:"estimate_id"`
	SnapshotID             OpaqueID `json:"pricing_snapshot_id"`
	MeasurementFingerprint string   `json:"measurement_fingerprint"`
}

// ValuedSubtotal is the exact known estimate lower bound. Amount is present
// only with complete valuation. Reference samples do not change cost coverage.
type MoneyPolicySummary struct {
	MoneyPolicyQuery
	AsOf             time.Time        `json:"as_of"`
	Revision         int64            `json:"revision"`
	Amount           *string          `json:"amount"`
	ValuedSubtotal   string           `json:"valued_subtotal"`
	Complete         bool             `json:"complete"`
	ScannedAttempts  int              `json:"scanned_attempts"`
	ValuedAttempts   int              `json:"valued_attempts"`
	NoEffectAttempts int              `json:"no_effect_attempts"`
	Gaps             []MoneyPolicyGap `json:"gaps"`
	// UnpricedReasons says why ValuedSubtotal leaves costs out: the missing
	// categories of the requests it values in part or not at all.
	UnpricedReasons           []string                       `json:"unpriced_reasons,omitempty"`
	HasMore                   bool                           `json:"has_more"`
	EstimateReferences        []MoneyPolicyEstimateReference `json:"estimate_references"`
	EstimateReferenceCount    int                            `json:"estimate_reference_count"`
	EstimateReferencesHasMore bool                           `json:"estimate_references_has_more"`
}

type MoneyPolicyReader interface {
	MoneyPolicySummary(context.Context, MoneyPolicyQuery) (MoneyPolicySummary, error)
}

type MoneyPolicyDecision struct {
	DecisionID     OpaqueID            `json:"decision_id"`
	AttemptID      OpaqueID            `json:"attempt_id"`
	ConfigRevision ConfigRevision      `json:"config_revision"`
	PolicyID       string              `json:"policy_id"`
	Outcome        string              `json:"outcome"`
	Reason         string              `json:"reason,omitempty"`
	Rule           *MoneyLimitRule     `json:"rule,omitempty"`
	Summary        *MoneyPolicySummary `json:"summary,omitempty"`
	CreatedAt      time.Time           `json:"created_at"`
}
