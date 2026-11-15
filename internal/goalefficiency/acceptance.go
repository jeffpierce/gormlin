package goalefficiency

import (
	"context"
	"fmt"
	"log/slog"
	"strings"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Service) RecordAcceptance(ctx context.Context, c seam.GoalEfficiencyAcceptanceCommand, actor seam.GoalEfficiencyOperatorContext) (seam.GoalEfficiencyAcceptanceEvent, error) {
	if err := s.ready(); err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	if c.SchemaVersion != seam.SchemaGoalEfficiencyAcceptance || c.CommandID == "" || c.GoalID == "" || c.GoalRevision == 0 {
		return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("exact goal revision is required")
	}
	if err := validateAcceptance(c); err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	home, err := s.home()
	if err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	if previous, found, err := home.ReplayEfficiencyAcceptance(ctx, c, actor); err != nil || found {
		if found {
			slog.Info("goal efficiency acceptance replayed", "module", "goalefficiency", "command_id", c.CommandID, "acceptance_id", previous.AcceptanceID, "goal_id", previous.GoalID)
		}
		return previous, err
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
		if receipt.Revision != c.GoalRevision {
			return seam.GoalEfficiencyAcceptanceEvent{}, seam.TypedError{Code: seam.CodeJobInvalid, Message: fmt.Sprintf("The completion receipt belongs to goal revision %d, not requested revision %d.", receipt.Revision, c.GoalRevision)}
		}
	}
	all, err := s.acceptances(ctx, actor.PrincipalID, "", "")
	if err != nil {
		return seam.GoalEfficiencyAcceptanceEvent{}, err
	}
	if c.Action != seam.GoalEfficiencyAccept {
		related, ok := findAccepted(all, c.RelatedAcceptanceID)
		if !ok {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("related accepted event unavailable")
		}
		if related.GoalID != c.GoalID || related.GoalRevision != c.GoalRevision {
			return seam.GoalEfficiencyAcceptanceEvent{}, seam.TypedError{Code: seam.CodeJobInvalid, Message: fmt.Sprintf("The related acceptance belongs to goal %s revision %d; use that exact goal and revision.", related.GoalID, related.GoalRevision)}
		}
	}
	if c.Action == seam.GoalEfficiencyAccept && c.SupersedesAcceptanceID != "" {
		if _, ok := findAccepted(all, c.SupersedesAcceptanceID); !ok {
			return seam.GoalEfficiencyAcceptanceEvent{}, fmt.Errorf("superseded acceptance unavailable")
		}
	}
	candidateID := out.AcceptanceID
	out, err = home.AppendEfficiencyAcceptance(ctx, out, c, actor)
	if err != nil {
		return out, err
	}
	message := "goal efficiency acceptance recorded"
	if out.AcceptanceID != candidateID {
		message = "goal efficiency acceptance replayed"
	}
	slog.Info(message, "module", "goalefficiency", "command_id", out.CommandID, "acceptance_id", out.AcceptanceID,
		"goal_id", out.GoalID, "goal_revision", out.GoalRevision, "action", out.Action)
	return out, nil
}

func findAccepted(all []seam.GoalEfficiencyAcceptanceEvent, id seam.OpaqueID) (seam.GoalEfficiencyAcceptanceEvent, bool) {
	for _, e := range all {
		if e.AcceptanceID == id && e.Action == seam.GoalEfficiencyAccept {
			return e, true
		}
	}
	return seam.GoalEfficiencyAcceptanceEvent{}, false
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
