package goalruntime

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) RecoverUnboundContinuations(ctx, lifetime context.Context, store commandBoundaryStore,
	principal, standing seam.OpaqueID, selectCurrent GoalContinuationSelection) error {
	if r == nil || r.store == nil || store == nil || selectCurrent == nil {
		return fmt.Errorf("goal continuation recovery requires a current selection reader")
	}
	var resultErr error
	for cursor := ""; ; {
		page, err := r.store.ListUnboundContinuationRecovery(ctx, principal, standing, cursor, 50)
		if err != nil {
			return errors.Join(resultErr, err)
		}
		for _, candidate := range page.Candidates {
			if err = r.recoverContinuation(ctx, lifetime, store, principal, standing, candidate, selectCurrent); err != nil {
				resultErr = errors.Join(resultErr, err)
			}
		}
		if page.NextCursor == "" {
			break
		}
		if page.NextCursor == cursor {
			return errors.Join(resultErr, fmt.Errorf("goal continuation recovery cursor repeated"))
		}
		cursor = page.NextCursor
	}
	return resultErr
}

func (r *Runtime) recoverContinuation(ctx, lifetime context.Context, store commandBoundaryStore, principal, standing seam.OpaqueID,
	candidate goals.ContinuationRecoveryCandidate, selectCurrent GoalContinuationSelection) error {
	d := candidate.Decision
	if candidate.Disposition != "eligible" {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: candidate.CauseCode,
			Cause: candidate.Cause, Target: d.Target.Current})
	}
	page, err := r.ReadGoal(ctx, seam.GoalReadQuery{GoalID: d.GoalID, PrincipalID: principal, StandingAgentID: standing, Limit: 1})
	if err != nil {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "goal_snapshot_read_failed",
			Cause: boundedRecoveryCause(err.Error()), Target: d.Target.Current})
	}
	if len(page.Goals) != 1 {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "goal_snapshot_unavailable",
			Cause: "The exact goal snapshot was unavailable during continuation recovery.", Target: d.Target.Current})
	}
	view := page.Goals[0]
	if view.State != seam.GoalActive {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "goal_not_active",
			Cause: "The goal is no longer active.", Target: d.Target.Current})
	}
	if !continuationTargetOnCurrentChain(d, view.Target, principal, standing) {
		// Decided before the goal was moved: it cannot run in the chat the goal left (its wake would be withdrawn
		// at delivery), and the goal's next decision in its new chat carries it on, so it is settled, not retried.
		if r.continuationLineage(d.GoalID, d, view.Target, standing) == lineageMovedFrom {
			return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "goal_moved",
				Cause: "The goal was moved to another chat after this continuation was decided; its next decision there continues it.", Target: view.Target.Current})
		}
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "target_chain_mismatch",
			Cause: "The saved continuation target is not present on the exact current committed target chain.", Target: view.Target.Current})
	}
	route, configRevision, err := selectCurrent(ctx, view.Target)
	if err != nil {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "selection_failed", CauseCode: "current_route_selection_failed",
			Cause: boundedRecoveryCause(err.Error()), Target: view.Target.Current})
	}
	if configRevision == 0 || !route.ProvenanceValid() {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "selection_failed", CauseCode: "current_route_selection_incomplete",
			Cause: "The current conversation route and model selection was incomplete.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	producer, identity, err := store.OpenGoalCommandWorkProducer(ctx, lifetime, principal, view.Target.Current, d.ContinuationCommand)
	if err != nil {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admission_failed", CauseCode: "goal_wake_producer_unavailable",
			Cause: boundedRecoveryCause(err.Error()), Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	if identity.StandingAgentID != standing || identity.ConversationID != view.Target.Current.ConversationID {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "producer_target_mismatch",
			Cause: "The wake producer did not match the exact current goal target.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	_, err = r.admitContinuation(ctx, store, producer, d.GoalID, d, view.Target.Current, seam.WorkBindingIntent{}, &route, configRevision, nil)
	if errors.Is(err, goals.ErrContinuationInactive) {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "goal_became_inactive",
			Cause: "The goal became inactive before the wake and binding committed.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	if err != nil {
		return r.recordRecoveryFailure(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admission_failed", CauseCode: "goal_wake_admission_failed",
			Cause: boundedRecoveryCause(err.Error()), Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admitted", Target: view.Target.Current, Route: recoveryRoute(route)})
}

func (r *Runtime) recordRecoveryFailure(ctx context.Context, decision seam.GoalContinuationDecision, observation seam.GoalContinuationRecoveryObservation) error {
	target := observation.Target
	route := "route_selection_unavailable"
	if observation.Route != nil {
		route = fmt.Sprintf("account_id=%s route_instance_id=%s route_type_id=%s billing_lane_id=%s vendor_model_id=%s execution_mode=%s configuration_revision=%d",
			observation.Route.AccountID, observation.Route.RouteInstanceID, observation.Route.RouteTypeID, observation.Route.BillingLaneID,
			observation.Route.VendorModelID, observation.Route.ExecutionMode, observation.Route.ConfigurationRevision)
	}
	recoveryErr := fmt.Errorf("goal continuation recovery failed: goal_id=%s decision_id=%s disposition=%s cause_code=%s conversation_id=%s standing_agent_id=%s head_id=%s generation=%d route={%s}: %s",
		decision.GoalID, decision.DecisionID, observation.Disposition, observation.CauseCode, target.ConversationID, target.StandingAgentID,
		target.HeadID, target.Generation, route, observation.Cause)
	if err := ctx.Err(); err != nil {
		return errors.Join(recoveryErr, err)
	}
	return errors.Join(recoveryErr, r.recordRecovery(ctx, decision, observation))
}

func boundedRecoveryCause(message string) string {
	safe, _ := diag.RedactOperatorSummary(strings.ToValidUTF8(message, "�"))
	safe = strings.Map(func(char rune) rune {
		if unicode.IsControl(char) {
			return ' '
		}
		return char
	}, safe)
	safe = strings.Join(strings.Fields(safe), " ")
	if len(safe) > 512 {
		safe = safe[:512]
		for !utf8.ValidString(safe) {
			safe = safe[:len(safe)-1]
		}
	}
	if safe == "" {
		return "The recovery dependency returned an empty error."
	}
	return safe
}

func (r *Runtime) recordRecovery(ctx context.Context, decision seam.GoalContinuationDecision, observation seam.GoalContinuationRecoveryObservation) error {
	return r.store.RecordContinuationRecoveryObservation(ctx, decision.DecisionID, observation)
}

func continuationTargetOnCurrentChain(decision seam.GoalContinuationDecision, current seam.GoalTarget, principal, standing seam.OpaqueID) bool {
	if current.ChainState == "unavailable" || decision.Target.StandingAgentID != standing || current.StandingAgentID != standing || decision.Target.Original != current.Original ||
		decision.Target.Current.StandingAgentID != standing || decision.Target.Current.ConversationID == "" {
		return false
	}
	return goalTargetIncludes(current, decision.Target.Current.ConversationID)
}

func recoveryRoute(route seam.RouteModelCoordinate) *seam.GoalContinuationRecoveryRoute {
	return &seam.GoalContinuationRecoveryRoute{AccountID: route.AccountID, RouteInstanceID: route.RouteInstanceID,
		RouteTypeID: route.RouteTypeID, BillingLaneID: route.BillingLaneID, VendorModelID: route.VendorModelID,
		ExecutionMode: route.ExecutionMode, ConfigurationRevision: route.ConfigurationRevision}
}
