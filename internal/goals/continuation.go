package goals

import (
	"context"
	"fmt"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) EvaluateGoalBoundary(ctx context.Context, obs seam.GoalContinuationObservation) (seam.GoalContinuationDecision, error) {
	if obs.GoalID == "" || (obs.BoundaryOperationID == "") == (obs.BoundaryCommandID == "") {
		return seam.GoalContinuationDecision{}, fmt.Errorf("goals: exact goal and exactly one boundary operation or command are required")
	}
	if obs.ObservedAt.IsZero() {
		obs.ObservedAt = time.Now().UTC()
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	g, err := s.load(obs.GoalID)
	if err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	// A boundary is one causal event even if progress or a user edit advanced
	// the goal revision before the terminal observer was retried: the first
	// decision for it stands.
	for _, d := range g.body.Decisions {
		if d.BoundaryOperationID == obs.BoundaryOperationID && d.BoundaryCommandID == obs.BoundaryCommandID {
			g.normalizeDecision(&d)
			return d, nil
		}
	}
	// Lifecycle and specification come from the latest state. A caller's
	// revision remains an observation, never a stale-write barrier.
	rev := g.revision()
	obs.GoalRevision = rev
	var endedChildren int
	obs.OutstandingChildWork, endedChildren = stillOutstanding(g, obs.OutstandingChildWork)
	original := g.body.Original
	target := seam.GoalTarget{PrincipalID: g.body.PrincipalID, StandingAgentID: g.body.StandingAgentID, Original: original, Current: original,
		SuccessorLinks: []seam.GoalTargetSuccessor{}, ChainState: "original"}
	if s.resolver != nil {
		if resolved, e := s.resolver.ResolveGoalTarget(ctx, target.PrincipalID, target.StandingAgentID, original); e == nil && resolved.PrincipalID == target.PrincipalID && resolved.StandingAgentID == target.StandingAgentID && resolved.Original == original {
			target = resolved
		} else {
			target.ChainState = "unavailable"
			target.ChainReason = "conversation successor chain could not be observed exactly"
		}
	} else {
		target.ChainState = "unavailable"
		target.ChainReason = "conversation successor reader is not composed"
	}
	if target.SuccessorLinks == nil {
		target.SuccessorLinks = []seam.GoalTargetSuccessor{}
	}
	spec := g.body.Spec
	normalized, err := normalizeBudgetObservations(spec.Budgets, obs.Budgets, obs.ObservedAt.UTC())
	if err != nil {
		return seam.GoalContinuationDecision{}, err
	}
	obs.Budgets = normalized
	decision := seam.GoalContinuationDecision{DecisionID: seam.NewOpaqueID(), GoalID: obs.GoalID, GoalRevision: rev, BoundaryOperationID: obs.BoundaryOperationID,
		BoundaryCommandID: obs.BoundaryCommandID, Outcome: seam.GoalBoundaryContinueReady, Target: target, BudgetObservations: cloneBudgetObservations(obs.Budgets),
		OutstandingDAGRuns: append([]seam.GoalDAGRunObservation(nil), obs.OutstandingDAGRuns...), RecordedAt: obs.ObservedAt.UTC()}
	before := g.body.State
	state, blocker, stalled := before, g.body.Blocker, 0
	if blocker == nil {
		blocker = obs.Blocker
	}
	switch {
	case state != seam.GoalActive:
		decision.Outcome, decision.Reason = seam.GoalBoundaryNotActive, string(state)
	case target.ChainState == "unavailable":
		decision.Outcome, decision.Reason = seam.GoalBoundaryCoverageUnavailable, "target_chain_unavailable"
		blocker = &seam.GoalBlocker{Kind: "target_chain_unavailable", Cause: target.ChainReason, MissingCoverage: []string{"controlled compaction successor chain"}}
		state = seam.GoalBlocked
	case blocker != nil:
		decision.Outcome, decision.Reason = seam.GoalBoundaryCoverageUnavailable, blocker.Kind
		state = seam.GoalBlocked
	default:
		unmeasured, exhausted := evaluateBudgets(spec.Budgets, obs.Budgets)
		switch {
		case unmeasured != "":
			decision.Outcome, decision.Reason = seam.GoalBoundaryCoverageUnavailable, "budget_measurement_unavailable"
			blocker = &seam.GoalBlocker{Kind: "budget_measurement_unavailable", Cause: "The selected budget cannot be measured with the available evidence.", MissingCoverage: []string{unmeasured}}
			state = seam.GoalBlocked
		case exhausted:
			decision.Outcome, decision.Reason = seam.GoalBoundaryNotActive, "budget_exhausted"
			state = seam.GoalBudgetExhausted
		case len(obs.OutstandingChildWork) > 0 || len(obs.OutstandingDAGRuns) > 0:
			decision.Outcome = seam.GoalBoundaryAwaitChildren
		case len(obs.PendingInboxItemIDs) > 0:
			decision.Outcome = seam.GoalBoundaryJoinInbox
			decision.ExistingInboxItems = append([]seam.OpaqueID(nil), obs.PendingInboxItemIDs...)
		default:
			if stalled = noProgressRun(g, obs.BoundaryOperationID, obs.ObservedAt.UTC()); stalled >= maxNoProgressContinuations {
				decision.Outcome, decision.Reason = seam.GoalBoundaryNotActive, noProgressBlockerKind
				blocker, state = noProgressBlocker(stalled), seam.GoalBlocked
			} else {
				decision.ContinuationCommand = seam.NewOpaqueID()
			}
		}
	}
	for _, b := range obs.Budgets {
		g.body.Budgets = appendBudgetObservation(g.body.Budgets, b)
	}
	if state != before {
		recordBoundaryState(g, obs, decision, state, blocker)
	}
	g.body.Decisions = append(g.body.Decisions, decision)
	if err = s.save(g); err != nil {
		return decision, err
	}
	s.logEvent("goal continuation boundary observed", "goal_id", obs.GoalID, "goal_revision", rev,
		"decision_id", decision.DecisionID, "boundary_operation_id", obs.BoundaryOperationID,
		"boundary_command_id", obs.BoundaryCommandID, "outcome", decision.Outcome,
		"reason", decision.Reason, "state", state, "pending_inbox_count", len(obs.PendingInboxItemIDs),
		"outstanding_child_count", len(obs.OutstandingChildWork), "ended_child_dropped_count", endedChildren,
		"outstanding_dag_run_count", len(obs.OutstandingDAGRuns), "no_progress_count", stalled)
	if stalled >= maxNoProgressContinuations {
		s.log.Info("goal continuation bound reached", "module", "goals", "receipt", true, "goal_id", obs.GoalID, "goal_revision", rev,
			"decision_id", decision.DecisionID, "boundary_operation_id", obs.BoundaryOperationID, "count", stalled,
			"bound", maxNoProgressContinuations, "state", state, "blocker", noProgressBlockerKind,
			"effect", "no further continuation; the goal is blocked until the operator resumes or stops it")
	}
	return decision, nil
}

func appendBudgetObservation(list []seam.GoalBudgetObservation, b seam.GoalBudgetObservation) []seam.GoalBudgetObservation {
	for _, old := range list {
		if old.BudgetID == b.BudgetID && old.ObservedAt.Equal(b.ObservedAt) {
			return list
		}
	}
	return append(list, b)
}

// recordBoundaryState commits a system-made lifecycle change as the goal's next
// revision, with a receipt that says the host, not a person, made it.
func recordBoundaryState(g *goal, obs seam.GoalContinuationObservation, d seam.GoalContinuationDecision, state seam.GoalState, blocker *seam.GoalBlocker) {
	g.body.State, g.body.Blocker = state, blocker
	revision := g.commitRevision(d.RecordedAt)
	g.body.Receipts = append(g.body.Receipts, seam.GoalReceipt{ReceiptID: seam.NewOpaqueID(), CommandID: seam.NewOpaqueID(), GoalID: g.id(),
		Revision: revision, State: state, Action: seam.GoalBoundaryAction, Actor: seam.GoalActorSystem, SourceOperation: obs.BoundaryOperationID,
		SourceCommand: obs.BoundaryCommandID, ObservedGoalRevision: obs.GoalRevision, CreatedAt: d.RecordedAt, Cancellation: "not_requested"})
}
