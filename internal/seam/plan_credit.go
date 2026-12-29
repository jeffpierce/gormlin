package seam

import "time"

// PlanCreditPlan is an Ollama subscription plan name.
type PlanCreditPlan string

const (
	PlanCreditFree   PlanCreditPlan = "free"
	PlanCreditPro    PlanCreditPlan = "pro"
	PlanCreditMax    PlanCreditPlan = "max"
	PlanCreditTeam   PlanCreditPlan = "team"
	PlanCreditCustom PlanCreditPlan = "custom"
)

// PlanCreditCoverage says how much of the period's attempts were valued.
type PlanCreditCoverage string

const (
	PlanCreditCoverageComplete    PlanCreditCoverage = "complete"
	PlanCreditCoveragePartial     PlanCreditCoverage = "partial"
	PlanCreditCoverageUnavailable PlanCreditCoverage = "unavailable"
)

// PlanCreditState is the estimate's position against the plan credit. The
// empty state means no meter applies.
type PlanCreditState string

const (
	PlanCreditStateNone       PlanCreditState = ""
	PlanCreditStateNormal     PlanCreditState = "normal"
	PlanCreditStateWarning    PlanCreditState = "warning"
	PlanCreditStateOverCredit PlanCreditState = "over_credit"
)

// PlanCreditSelection is the plan an operator picks for an account; the empty
// value clears the plan. It differs from PlanCreditPlan, which names a plan an
// account is projected under.
type PlanCreditSelection string

const (
	PlanSelectionNone   PlanCreditSelection = ""
	PlanSelectionFree   PlanCreditSelection = "free"
	PlanSelectionPro    PlanCreditSelection = "pro"
	PlanSelectionMax    PlanCreditSelection = "max"
	PlanSelectionTeam   PlanCreditSelection = "team"
	PlanSelectionCustom PlanCreditSelection = "custom"
)

// AccountPlanCreditEdit changes one Ollama account's published plan estimate.
// An empty Plan clears the plan and its custom amount. BillingDay is optional
// only while the plan is unset; a configured plan needs a reset anchor.
type AccountPlanCreditEdit struct {
	AccountID    string              `json:"account_id"`
	Plan         PlanCreditSelection `json:"plan"`
	BillingDay   *int                `json:"billing_day,omitempty"`
	CustomAmount string              `json:"custom_amount,omitempty"`
}

// PlanCreditProjection is a published-price estimate, not vendor billing.
type PlanCreditProjection struct {
	Plan             PlanCreditPlan `json:"plan"`
	BillingDay       *int           `json:"billing_day,omitempty"`
	CreditAmount     string         `json:"credit_amount"`
	PeriodStart      *time.Time     `json:"period_start,omitempty"`
	PeriodEnd        *time.Time     `json:"period_end,omitempty"`
	ResetAt          *time.Time     `json:"reset_at,omitempty"`
	EstimatedSpend   string         `json:"estimated_spend"`
	Currency         string         `json:"currency"`
	AttemptCount     int            `json:"attempt_count"`
	UnpricedAttempts int            `json:"unpriced_attempts"`
	// UnpricedReasons says what EstimatedSpend leaves out, as codes.
	UnpricedReasons []string           `json:"unpriced_reasons,omitempty"`
	Coverage        PlanCreditCoverage `json:"coverage"`
	State           PlanCreditState    `json:"state"`
	Reason          string             `json:"reason,omitempty"`
}

type UsagePlanCredit struct {
	AccountID  string               `json:"account_id"`
	PlanCredit PlanCreditProjection `json:"plan_credit"`
}
