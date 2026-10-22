package goalefficiency

import (
	"context"
	"database/sql"
	"fmt"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) RecordAcceptance(ctx context.Context, c seam.GoalEfficiencyAcceptanceCommand, actor seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAcceptanceEvent, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	if actor.PrincipalID == "" || actor.Actor != seam.GoalActorOperator || c.SchemaVersion != seam.SchemaGoalEfficiencyAcceptance || c.CommandID == "" || c.GoalID == "" || c.GoalRevision == 0 {
		return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("operator context and exact goal revision are required")
	}
	if err := validateAcceptance(c); err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	spec, err := s.specs.ReadGoalSpecRevision(ctx, actor.PrincipalID, c.GoalID, c.GoalRevision)
	if err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("exact goal specification unavailable: %w", err)
	}
	out := seam.GoalEfficiencyAcceptanceEvent{AcceptanceID: seam.NewOpaqueID(), CommandID: c.CommandID, Action: c.Action, GoalID: c.GoalID, GoalRevision: c.GoalRevision, SpecDigest: spec.SpecDigest, CompletionReceiptID: c.CompletionReceiptID, ComparableScope: strings.TrimSpace(c.ComparableScope), Complexity: strings.TrimSpace(c.Complexity), Summary: strings.TrimSpace(c.Summary), EvidenceRefs: append([]seam.OpaqueID{}, c.EvidenceRefs...), RelatedAcceptanceID: c.RelatedAcceptanceID, SupersedesAcceptanceID: c.SupersedesAcceptanceID, PrincipalID: actor.PrincipalID, Actor: actor.Actor, SourceConversationID: actor.SourceConversationID, CreatedAt: now()}
	if c.Action == seam.GoalEfficiencyAccept {
		receipt, readErr := s.receipts.CompletionReceipt(ctx, actor.PrincipalID, c.GoalID, c.CompletionReceiptID)
		if readErr != nil {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("exact completion receipt unavailable: %w", readErr)
		}
		if receipt.Action != seam.GoalComplete || receipt.Completion == nil || receipt.Revision != c.GoalRevision || receipt.GoalID != c.GoalID {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("acceptance requires a matching completed goal revision and receipt")
		}
	}
	tx, err := s.ledger.BeginWrite(ctx)
	if err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	defer tx.Rollback()
	var priorPrincipal, priorJSON string
	err = tx.QueryRow(ctx, "SELECT principal_id,record_json FROM goal_efficiency_acceptances WHERE command_id=?", string(c.CommandID)).Scan(&priorPrincipal, &priorJSON)
	if err == nil {
		if priorPrincipal != string(actor.PrincipalID) {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("command is unavailable under this principal")
		}
		var old seam.GoalEfficiencyAcceptanceEvent
		if err = unmarshal(priorJSON, &old); err != nil {
			return old, err
		}
		if !acceptanceReplayMatches(c, old) {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("command ID was already used for a different acceptance payload")
		}
		return old, nil
	}
	if err != sql.ErrNoRows {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	if c.Action != seam.GoalEfficiencyAccept {
		var relatedPrincipal, relatedGoal string
		if err = tx.QueryRow(ctx, "SELECT principal_id,goal_id FROM goal_efficiency_acceptances WHERE acceptance_id=? AND action='accept'", string(c.RelatedAcceptanceID)).Scan(&relatedPrincipal, &relatedGoal); err != nil {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("related accepted event unavailable: %w", err)
		}
		if relatedPrincipal != string(actor.PrincipalID) || relatedGoal != string(c.GoalID) {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("related event belongs to another goal or principal")
		}
	}
	if c.Action == seam.GoalEfficiencyAccept && c.SupersedesAcceptanceID != "" {
		var p string
		if err = tx.QueryRow(ctx, "SELECT principal_id FROM goal_efficiency_acceptances WHERE acceptance_id=? AND action='accept'", string(c.SupersedesAcceptanceID)).Scan(&p); err != nil {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("superseded acceptance unavailable: %w", err)
		}
		if p != string(actor.PrincipalID) {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("superseded event belongs to another principal")
		}
	}
	data, err := marshal(out)
	if err != nil {
		return out, err
	}
	if _, err = tx.Exec(ctx, "INSERT INTO goal_efficiency_acceptances(acceptance_id,principal_id,goal_id,command_id,action,related_acceptance_id,supersedes_acceptance_id,created_at,record_json) VALUES(?,?,?,?,?,?,?,?,?)", string(out.AcceptanceID), string(actor.PrincipalID), string(c.GoalID), string(c.CommandID), string(c.Action), string(c.RelatedAcceptanceID), string(c.SupersedesAcceptanceID), out.CreatedAt.Format(timeFormat), data); err != nil {
		return out, err
	}
	if _, err = nextRevision(ctx, tx); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

func acceptanceReplayMatches(c seam.GoalEfficiencyAcceptanceCommand, saved seam.GoalEfficiencyAcceptanceEvent) bool {
	if c.Action != saved.Action || c.GoalID != saved.GoalID || c.GoalRevision != saved.GoalRevision ||
		c.CompletionReceiptID != saved.CompletionReceiptID || strings.TrimSpace(c.ComparableScope) != saved.ComparableScope ||
		strings.TrimSpace(c.Complexity) != saved.Complexity || strings.TrimSpace(c.Summary) != saved.Summary ||
		c.RelatedAcceptanceID != saved.RelatedAcceptanceID || c.SupersedesAcceptanceID != saved.SupersedesAcceptanceID ||
		len(c.EvidenceRefs) != len(saved.EvidenceRefs) {
		return false
	}
	for i := range c.EvidenceRefs {
		if c.EvidenceRefs[i] != saved.EvidenceRefs[i] {
			return false
		}
	}
	return true
}

func validateAcceptance(c seam.GoalEfficiencyAcceptanceCommand) error {
	switch c.Action {
	case seam.GoalEfficiencyAccept:
		if c.CompletionReceiptID == "" || strings.TrimSpace(c.ComparableScope) == "" || strings.TrimSpace(c.Complexity) == "" || strings.TrimSpace(c.Summary) == "" || len(c.EvidenceRefs) == 0 || c.RelatedAcceptanceID != "" {
			return fmt.Errorf("acceptance requires a completion receipt, scope, complexity, summary, and evidence")
		}
	case seam.GoalEfficiencyRevoke:
		if c.RelatedAcceptanceID == "" || strings.TrimSpace(c.Summary) == "" {
			return fmt.Errorf("revocation requires the accepted event and a reason")
		}
	case seam.GoalEfficiencyRework:
		if c.RelatedAcceptanceID == "" || strings.TrimSpace(c.Summary) == "" || len(c.EvidenceRefs) == 0 {
			return fmt.Errorf("rework requires the accepted event, summary, and later-work evidence")
		}
	default:
		return fmt.Errorf("unsupported acceptance action")
	}
	return nil
}
