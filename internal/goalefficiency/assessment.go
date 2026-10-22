package goalefficiency

import (
	"context"
	"database/sql"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Assess(ctx context.Context, command seam.GoalEfficiencyAssessCommand, operator seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAssessment, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}
	if operator.PrincipalID == "" || operator.Actor != seam.GoalActorOperator || command.SchemaVersion != seam.SchemaGoalEfficiencyAssess || command.CommandID == "" || command.AcceptanceID == "" || command.RubricID == "" || command.RubricVersion == 0 {
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("operator context and exact acceptance and rubric version required")
	}
	readTx, err := s.ledger.BeginRead(ctx)
	if err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}
	if saved, exists, readErr := assessmentCommand(ctx, readTx, command, operator.PrincipalID); readErr != nil || exists {
		_ = readTx.Close()
		return saved, readErr
	}
	var raw string
	if err = readTx.QueryRow(ctx, "SELECT record_json FROM goal_efficiency_acceptances WHERE acceptance_id=? AND principal_id=? AND action='accept'", string(command.AcceptanceID), string(operator.PrincipalID)).Scan(&raw); err != nil {
		_ = readTx.Close()
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("accepted completion unavailable")
	}
	var first seam.GoalEfficiencyAcceptanceEvent
	if err = unmarshal(raw, &first); err != nil {
		_ = readTx.Close()
		return seam.GoalEfficiencyAssessment{}, err
	}
	chain, chainErr := loadAcceptanceLineage(ctx, readTx, first)
	lineageState, lineageReason, err := acceptanceLineageStatus(ctx, readTx, chain)
	if err != nil {
		_ = readTx.Close()
		return seam.GoalEfficiencyAssessment{}, err
	}
	if chainErr != nil {
		lineageState, lineageReason = "unknown", "Linked acceptance history is unavailable or cyclic."
	}
	var rubric seam.GoalEfficiencyRubricVersion
	if err = readTx.QueryRow(ctx, "SELECT record_json FROM goal_efficiency_rubrics WHERE rubric_id=? AND version=? AND principal_id=?", string(command.RubricID), command.RubricVersion, string(operator.PrincipalID)).Scan(&raw); err != nil {
		_ = readTx.Close()
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("rubric version unavailable")
	}
	if err = unmarshal(raw, &rubric); err != nil {
		_ = readTx.Close()
		return seam.GoalEfficiencyAssessment{}, err
	}
	if err = readTx.Close(); err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}

	comparable := true
	for _, item := range chain {
		if item.ComparableScope != rubric.ComparableScope || item.Complexity != rubric.Complexity {
			comparable = false
		}
	}
	snapshots, attempts, evidenceState, evidenceReason := collectLineageEvidence(ctx, s.goals, s.specs, s.receipts, chain)
	state, reason := mergeEvidenceState(lineageState, lineageReason, evidenceState, evidenceReason)
	token := tokenAttemptResult(rubric.TokenBaseline, attempts, snapshots, state, reason, comparable)
	money := moneyAttemptResult(rubric.MoneyBaseline, attempts, snapshots, state, reason, comparable)
	out := seam.GoalEfficiencyAssessment{
		AssessmentID: seam.NewOpaqueID(), CommandID: command.CommandID, AcceptanceID: first.AcceptanceID,
		RubricID: rubric.RubricID, RubricVersion: rubric.Version, GoalID: first.GoalID,
		GoalRevision: first.GoalRevision, SpecDigest: first.SpecDigest, CompletionReceiptID: first.CompletionReceiptID,
		ComparableScope: first.ComparableScope, Complexity: first.Complexity,
		EvidenceFingerprint: fingerprint(chain, rubric, snapshots), LinkedCompletions: linkedCompletions(chain, snapshots),
		Token: token, Money: money, CreatedAt: now(),
	}
	out.Eligibility, out.EligibilityReason = overall(token, money, rubric.TokenBaseline != nil, rubric.MoneyBaseline != nil)

	writeTx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return out, err
	}
	defer writeTx.Rollback()
	if saved, exists, readErr := assessmentCommand(ctx, writeTx, command, operator.PrincipalID); readErr != nil || exists {
		return saved, readErr
	}
	currentChain, currentErr := loadAcceptanceLineage(ctx, writeTx, first)
	if currentErr != nil || !sameLineage(chain, currentChain) {
		markMetricsIncomplete(&out, "Acceptance lineage changed or became unavailable while the assessment was being prepared.")
	} else if currentState, currentReason, statusErr := acceptanceLineageStatus(ctx, writeTx, currentChain); statusErr != nil || currentState != "complete" {
		reason := currentReason
		if statusErr != nil {
			reason = "Acceptance status could not be confirmed at assessment commit."
		}
		markMetricsIncomplete(&out, reason)
	}
	data, err := marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = writeTx.Exec(ctx, "INSERT INTO goal_efficiency_assessments(assessment_id,principal_id,goal_id,command_id,acceptance_id,rubric_id,rubric_version,created_at,record_json) VALUES(?,?,?,?,?,?,?,?,?)", string(out.AssessmentID), string(operator.PrincipalID), string(out.GoalID), string(command.CommandID), string(out.AcceptanceID), string(out.RubricID), out.RubricVersion, out.CreatedAt.Format(timeFormat), data); err != nil {
		return out, err
	}
	if _, err = nextRevision(ctx, writeTx); err != nil {
		return out, err
	}
	if err = writeTx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func assessmentCommand(ctx context.Context, tx queryRows, command seam.GoalEfficiencyAssessCommand, principal seam.OpaqueID) (seam.GoalEfficiencyAssessment, bool, error) {
	var owner, raw string
	err := tx.QueryRow(ctx, "SELECT principal_id,record_json FROM goal_efficiency_assessments WHERE command_id=?", string(command.CommandID)).Scan(&owner, &raw)
	if err == sql.ErrNoRows {
		return seam.GoalEfficiencyAssessment{}, false, nil
	}
	if err != nil {
		return seam.GoalEfficiencyAssessment{}, false, err
	}
	if owner != string(principal) {
		return seam.GoalEfficiencyAssessment{}, false, fmt.Errorf("command is unavailable under this principal")
	}
	var saved seam.GoalEfficiencyAssessment
	if err = unmarshal(raw, &saved); err != nil {
		return saved, false, err
	}
	if saved.AcceptanceID != command.AcceptanceID || saved.RubricID != command.RubricID || saved.RubricVersion != command.RubricVersion {
		return seam.GoalEfficiencyAssessment{}, false, fmt.Errorf("command ID was already used for a different assessment payload")
	}
	return saved, true, nil
}

func sameLineage(left, right []seam.GoalEfficiencyAcceptanceEvent) bool {
	if len(left) != len(right) {
		return false
	}
	for i := range left {
		if left[i].AcceptanceID != right[i].AcceptanceID {
			return false
		}
	}
	return true
}

func mergeEvidenceState(a, aReason, b, bReason string) (string, string) {
	if a == "unknown" || b == "unknown" {
		return "unknown", firstReason(aReason, bReason)
	}
	if a == "incomplete" || b == "incomplete" {
		return "incomplete", firstReason(aReason, bReason)
	}
	return "complete", ""
}

func firstReason(a, b string) string {
	if a != "" {
		return a
	}
	return b
}

func markMetricsIncomplete(out *seam.GoalEfficiencyAssessment, reason string) {
	for _, metric := range []*seam.GoalEfficiencyMetricResult{&out.Token, &out.Money} {
		if metric.State == "unconfigured" {
			continue
		}
		metric.State, metric.Coverage, metric.Reason = "incomplete", "incomplete", reason
		metric.Observed, metric.Ratio = nil, nil
	}
	out.Eligibility, out.EligibilityReason = overall(out.Token, out.Money, out.Token.State != "unconfigured", out.Money.State != "unconfigured")
}
