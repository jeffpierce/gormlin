package seam

import (
	"context"
	"time"
)

const CodeTimeLimit Code = "ERR-TIME-LIMIT"

// Time limits use the same exact lane and explicit UTC window as request policy.
// They remain distinct rules: an elapsed duration is not a request count.
type TimeLimitRule struct {
	PolicyID          string            `json:"policy_id"`
	Scope             RequestLimitScope `json:"scope"`
	Enabled           bool              `json:"enabled"`
	LimitMilliseconds int64             `json:"limit_milliseconds"`
	WindowStart       time.Time         `json:"window_start"`
	WindowEnd         time.Time         `json:"window_end"`
	InactiveReason    string            `json:"inactive_reason,omitempty"`
}

type TimePolicyQuery = RequestPolicyQuery

// Gap counts concern the scanned candidate records only; HasMore says when the
// candidate set is incomplete. Samples are bounded detail references, not totals.
type TimePolicyGap struct {
	Reason           string     `json:"reason"`
	AttemptCount     int        `json:"attempt_count"`
	SampleAttemptIDs []OpaqueID `json:"sample_attempt_ids"`
}

type TimePolicySummary struct {
	TimePolicyQuery
	AsOf                time.Time       `json:"as_of"`
	Revision            int64           `json:"revision"`
	ElapsedMilliseconds int64           `json:"elapsed_milliseconds"`
	Complete            bool            `json:"complete"`
	ScannedAttempts     int             `json:"scanned_attempts"`
	QualifiedIntervals  int             `json:"qualified_intervals"`
	OpenIntervals       int             `json:"open_intervals"`
	NoEffectAttempts    int             `json:"no_effect_attempts"`
	Gaps                []TimePolicyGap `json:"gaps"`
	HasMore             bool            `json:"has_more"`
}

type TimePolicyReader interface {
	TimePolicySummary(context.Context, TimePolicyQuery) (TimePolicySummary, error)
}

// The admission writer retains this immutable observation with its usage
// attempt. Coverage belongs to this measurement; it does not change tokens or
// billing evidence. A known reached lower bound remains a reached limit.
type TimePolicyDecision struct {
	DecisionID     OpaqueID           `json:"decision_id"`
	AttemptID      OpaqueID           `json:"attempt_id"`
	ConfigRevision ConfigRevision     `json:"config_revision"`
	PolicyID       string             `json:"policy_id"`
	Outcome        string             `json:"outcome"`
	Reason         string             `json:"reason,omitempty"`
	Rule           *TimeLimitRule     `json:"rule,omitempty"`
	Summary        *TimePolicySummary `json:"summary,omitempty"`
	CreatedAt      time.Time          `json:"created_at"`
}

// The current host qualifies the exact attempt, not merely a running agent or
// a historical operation. False does not establish when an unknown owner ended.
type UsageAttemptActivity interface {
	IsUsageAttemptActive(context.Context, OpaqueID, OpaqueID) (bool, error)
}
