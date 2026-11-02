package seam

import (
	"context"
	"time"
)

const (
	SchemaGoalEfficiencyRubric     = "gormlin.goals.efficiency.rubric.v1"
	SchemaGoalEfficiencyAcceptance = "gormlin.goals.efficiency.acceptance.v1"
	SchemaGoalEfficiencyAssess     = "gormlin.goals.efficiency.assess.v1"
	SchemaGoalEfficiencyHistory    = "gormlin.goals.efficiency.history.v1"
)

type GoalEfficiencyAction string

const (
	GoalEfficiencyAccept GoalEfficiencyAction = "accept"
	GoalEfficiencyRevoke GoalEfficiencyAction = "revoke"
	GoalEfficiencyRework GoalEfficiencyAction = "rework"
)

// The context is host stamped from the operator endpoint. No caller JSON
// contains actor or principal provenance.
type GoalEfficiencyOperatorContext struct {
	PrincipalID          OpaqueID
	Actor                GoalActor
	SourceConversationID OpaqueID
}

type GoalEfficiencyTokenBaseline struct {
	Metric       string     `json:"metric"`
	Value        string     `json:"value"`
	EvidenceRefs []OpaqueID `json:"evidence_refs"`
}

type GoalEfficiencyMoneyBaseline struct {
	Kind         string     `json:"kind"`
	Currency     string     `json:"currency"`
	Value        string     `json:"value"`
	EvidenceRefs []OpaqueID `json:"evidence_refs"`
}

type GoalEfficiencyRubricCommand struct {
	SchemaVersion   string                       `json:"schema_version"`
	CommandID       OpaqueID                     `json:"command_id"`
	RubricID        OpaqueID                     `json:"rubric_id,omitempty"`
	Name            string                       `json:"name"`
	ComparableScope string                       `json:"comparable_scope_key"`
	Complexity      string                       `json:"complexity_label"`
	TokenBaseline   *GoalEfficiencyTokenBaseline `json:"token_baseline,omitempty"`
	MoneyBaseline   *GoalEfficiencyMoneyBaseline `json:"money_baseline,omitempty"`
}

type GoalEfficiencyRubricVersion struct {
	RubricID        OpaqueID                     `json:"rubric_id"`
	Version         uint64                       `json:"version"`
	PreviousVersion uint64                       `json:"previous_version,omitempty"`
	Name            string                       `json:"name"`
	ComparableScope string                       `json:"comparable_scope_key"`
	Complexity      string                       `json:"complexity_label"`
	TokenBaseline   *GoalEfficiencyTokenBaseline `json:"token_baseline,omitempty"`
	MoneyBaseline   *GoalEfficiencyMoneyBaseline `json:"money_baseline,omitempty"`
	PrincipalID     OpaqueID                     `json:"principal_id"`
	Actor           GoalActor                    `json:"actor"`
	CreatedAt       time.Time                    `json:"created_at"`
}

type GoalEfficiencyAcceptanceCommand struct {
	SchemaVersion          string               `json:"schema_version"`
	CommandID              OpaqueID             `json:"command_id"`
	Action                 GoalEfficiencyAction `json:"action"`
	GoalID                 OpaqueID             `json:"goal_id"`
	GoalRevision           uint64               `json:"goal_revision"`
	CompletionReceiptID    OpaqueID             `json:"completion_receipt_id,omitempty"`
	ComparableScope        string               `json:"comparable_scope_key,omitempty"`
	Complexity             string               `json:"complexity_label,omitempty"`
	Summary                string               `json:"summary,omitempty"`
	EvidenceRefs           []OpaqueID           `json:"evidence_refs"`
	RelatedAcceptanceID    OpaqueID             `json:"related_acceptance_id,omitempty"`
	SupersedesAcceptanceID OpaqueID             `json:"supersedes_acceptance_id,omitempty"`
}

type GoalEfficiencyAcceptanceEvent struct {
	AcceptanceID           OpaqueID             `json:"acceptance_id"`
	CommandID              OpaqueID             `json:"command_id"`
	Action                 GoalEfficiencyAction `json:"action"`
	GoalID                 OpaqueID             `json:"goal_id"`
	GoalRevision           uint64               `json:"goal_revision"`
	SpecDigest             string               `json:"spec_digest"`
	CompletionReceiptID    OpaqueID             `json:"completion_receipt_id,omitempty"`
	ComparableScope        string               `json:"comparable_scope_key,omitempty"`
	Complexity             string               `json:"complexity_label,omitempty"`
	Summary                string               `json:"summary,omitempty"`
	EvidenceRefs           []OpaqueID           `json:"evidence_refs"`
	RelatedAcceptanceID    OpaqueID             `json:"related_acceptance_id,omitempty"`
	SupersedesAcceptanceID OpaqueID             `json:"supersedes_acceptance_id,omitempty"`
	PrincipalID            OpaqueID             `json:"principal_id"`
	Actor                  GoalActor            `json:"actor"`
	SourceConversationID   OpaqueID             `json:"source_conversation_id,omitempty"`
	CreatedAt              time.Time            `json:"created_at"`
}

type GoalEfficiencyAssessCommand struct {
	SchemaVersion string   `json:"schema_version"`
	CommandID     OpaqueID `json:"command_id"`
	AcceptanceID  OpaqueID `json:"acceptance_id"`
	RubricID      OpaqueID `json:"rubric_id"`
	RubricVersion uint64   `json:"rubric_version"`
}

type GoalEfficiencyMetricResult struct {
	State                 GoalEfficiencyState `json:"state"`
	Metric                string              `json:"metric,omitempty"`
	Kind                  string              `json:"kind,omitempty"`
	Currency              string              `json:"currency,omitempty"`
	Baseline              *string             `json:"baseline,omitempty"`
	Observed              *string             `json:"observed,omitempty"`
	Ratio                 *string             `json:"ratio,omitempty"`
	Coverage              string              `json:"coverage"`
	Reason                string              `json:"reason,omitempty"`
	AccountingSnapshotIDs []OpaqueID          `json:"accounting_snapshot_ids"`
}

type GoalEfficiencyAssessment struct {
	AssessmentID        OpaqueID                   `json:"assessment_id"`
	CommandID           OpaqueID                   `json:"command_id"`
	AcceptanceID        OpaqueID                   `json:"acceptance_id"`
	RubricID            OpaqueID                   `json:"rubric_id"`
	RubricVersion       uint64                     `json:"rubric_version"`
	GoalID              OpaqueID                   `json:"goal_id"`
	GoalRevision        uint64                     `json:"goal_revision"`
	SpecDigest          string                     `json:"spec_digest"`
	CompletionReceiptID OpaqueID                   `json:"completion_receipt_id"`
	ComparableScope     string                     `json:"comparable_scope_key"`
	Complexity          string                     `json:"complexity_label"`
	EvidenceFingerprint string                     `json:"evidence_fingerprint"`
	LinkedCompletions   []GoalEfficiencyCompletion `json:"linked_completions"`
	Eligibility         GoalEfficiencyState        `json:"eligibility"`
	EligibilityReason   string                     `json:"eligibility_reason,omitempty"`
	Token               GoalEfficiencyMetricResult `json:"token"`
	Money               GoalEfficiencyMetricResult `json:"money"`
	CreatedAt           time.Time                  `json:"created_at"`
}

type GoalEfficiencyCompletion struct {
	GoalID                OpaqueID   `json:"goal_id"`
	GoalRevision          uint64     `json:"goal_revision"`
	SpecDigest            string     `json:"spec_digest"`
	CompletionReceiptID   OpaqueID   `json:"completion_receipt_id"`
	AccountingSnapshotIDs []OpaqueID `json:"accounting_snapshot_ids"`
}

type GoalEfficiencyHistoryQuery struct {
	SchemaVersion   string   `json:"schema_version"`
	PrincipalID     OpaqueID `json:"principal_id,omitempty"`
	StandingAgentID OpaqueID `json:"standing_agent_id,omitempty"`
	GoalID          OpaqueID `json:"goal_id,omitempty"`
	Limit           int      `json:"limit,omitempty"`
	Cursor          string   `json:"cursor,omitempty"`
}

type GoalEfficiencyHistoryReply struct {
	OwnerRevision uint64                          `json:"owner_revision"`
	Rubrics       []GoalEfficiencyRubricVersion   `json:"rubrics"`
	Acceptances   []GoalEfficiencyAcceptanceEvent `json:"acceptances"`
	Assessments   []GoalEfficiencyAssessment      `json:"assessments"`
	NextCursor    string                          `json:"next_cursor,omitempty"`
}

type GoalEfficiencyAuthority interface {
	RecordRubricVersion(context.Context, GoalEfficiencyRubricCommand, GoalEfficiencyOperatorContext) (GoalEfficiencyRubricVersion, error)
	RecordAcceptance(context.Context, GoalEfficiencyAcceptanceCommand, GoalEfficiencyOperatorContext) (GoalEfficiencyAcceptanceEvent, error)
	Assess(context.Context, GoalEfficiencyAssessCommand, GoalEfficiencyOperatorContext) (GoalEfficiencyAssessment, error)
	ReadHistory(context.Context, GoalEfficiencyHistoryQuery) (GoalEfficiencyHistoryReply, error)
}
