package goalefficiency

import (
	"context"
	"fmt"
	"log/slog"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) Assess(ctx context.Context, command seam.GoalEfficiencyAssessCommand, operator seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAssessment, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}
	if operator.PrincipalID == "" || operator.Actor != seam.GoalActorOperator || command.SchemaVersion != seam.SchemaGoalEfficiencyAssess || command.CommandID == "" || command.AcceptanceID == "" || command.RubricID == "" || command.RubricVersion == 0 {
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("operator context and exact acceptance and rubric version required")
	}
	all, err := s.acceptances(ctx, operator.PrincipalID, "", "")
	if err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}
	first, ok := findAccepted(all, command.AcceptanceID)
	if !ok || first.PrincipalID != operator.PrincipalID {
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("accepted completion unavailable")
	}
	chain, chainErr := loadAcceptanceLineage(all, first)
	lineageState, lineageReason := acceptanceLineageStatus(all, chain)
	if chainErr != nil {
		lineageState, lineageReason = "unknown", "Linked acceptance history is unavailable or cyclic."
	}
	rubrics, err := s.readRubrics()
	if err != nil {
		return seam.GoalEfficiencyAssessment{}, err
	}
	var rubric seam.GoalEfficiencyRubricVersion
	found := false
	for _, r := range rubrics {
		if r.RubricID == command.RubricID && r.Version == command.RubricVersion && r.PrincipalID == operator.PrincipalID {
			rubric, found = r, true
		}
	}
	if !found {
		return seam.GoalEfficiencyAssessment{}, fmt.Errorf("rubric version unavailable")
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

	// The lineage is checked again after the evidence was gathered, so an
	// acceptance recorded meanwhile marks this result incomplete.
	latest, latestErr := s.acceptances(ctx, operator.PrincipalID, "", "")
	currentChain, currentErr := loadAcceptanceLineage(latest, first)
	if latestErr != nil || currentErr != nil || !sameLineage(chain, currentChain) {
		markMetricsIncomplete(&out, "Acceptance lineage changed or became unavailable while the assessment was being prepared.")
	} else if currentState, currentReason := acceptanceLineageStatus(latest, currentChain); currentState != "complete" {
		markMetricsIncomplete(&out, currentReason)
	}
	s.mu.Lock()
	s.assessments = append(s.assessments, assessmentRecord{principal: operator.PrincipalID, assessment: out})
	s.mu.Unlock()
	slog.Info("goal efficiency assessed", "module", "goalefficiency", "assessment_id", out.AssessmentID, "goal_id", out.GoalID,
		"acceptance_id", out.AcceptanceID, "rubric_id", out.RubricID, "rubric_version", out.RubricVersion, "eligibility", out.Eligibility)
	return out, nil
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
