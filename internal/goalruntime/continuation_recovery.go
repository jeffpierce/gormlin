package goalruntime

import (
	"context"
	"errors"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (r *Runtime) RecoverUnboundContinuations(ctx, lifetime context.Context, store commandBoundaryStore,
	principal, standing seam.OpaqueID, selectCurrent GoalContinuationSelection) error {
	if r == nil || r.store == nil || store == nil || principal == "" || standing == "" || selectCurrent == nil {
		return fmt.Errorf("goal continuation recovery requires exact owner scope and current selection reader")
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
		return err
	}
	if len(page.Goals) != 1 {
		return fmt.Errorf("goal continuation recovery target is unavailable")
	}
	view := page.Goals[0]
	if view.State != seam.GoalActive {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "goal_not_active",
			Cause: "The goal is no longer active.", Target: d.Target.Current})
	}
	if !continuationTargetOnCurrentChain(d, view.Target, principal, standing) {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "target_chain_mismatch",
			Cause: "The saved continuation target is not present on the exact current committed target chain.", Target: view.Target.Current})
	}
	route, configRevision, err := selectCurrent(ctx, view.Target)
	if err != nil {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "selection_failed", CauseCode: "current_route_selection_failed",
			Cause: "The current conversation route and model selection could not be resolved.", Target: view.Target.Current})
	}
	if configRevision == 0 || route.ConfigurationRevision != configRevision || !route.ProvenanceValid() {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "selection_failed", CauseCode: "current_route_selection_incomplete",
			Cause: "The current conversation route and model selection was incomplete.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	producer, identity, err := store.OpenGoalCommandWorkProducer(ctx, lifetime, principal, view.Target.Current, d.ContinuationCommand)
	if err != nil {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admission_failed", CauseCode: "goal_wake_producer_unavailable",
			Cause: "The existing conversation wake producer could not be opened.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	if identity.PrincipalID != principal || identity.StandingAgentID != standing || identity.ConversationID != view.Target.Current.ConversationID {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "target_unavailable", CauseCode: "producer_target_mismatch",
			Cause: "The wake producer did not match the exact current goal target.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	_, err = r.admitContinuation(ctx, store, producer, d.GoalID, d, view.Target.Current, seam.WorkBindingIntent{}, &route, configRevision, nil)
	if errors.Is(err, goals.ErrContinuationInactive) {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "superseded", CauseCode: "goal_became_inactive",
			Cause: "The goal became inactive before the wake and binding committed.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	if err != nil {
		return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admission_failed", CauseCode: "goal_wake_admission_failed",
			Cause: "The existing conversation wake admission did not commit.", Target: view.Target.Current, Route: recoveryRoute(route)})
	}
	return r.recordRecovery(ctx, d, seam.GoalContinuationRecoveryObservation{Disposition: "admitted", Target: view.Target.Current, Route: recoveryRoute(route)})
}

func (r *Runtime) recordRecovery(ctx context.Context, decision seam.GoalContinuationDecision, observation seam.GoalContinuationRecoveryObservation) error {
	return r.store.RecordContinuationRecoveryObservation(ctx, decision.DecisionID, observation)
}

func continuationTargetOnCurrentChain(decision seam.GoalContinuationDecision, current seam.GoalTarget, principal, standing seam.OpaqueID) bool {
	if current.ChainState == "unavailable" || decision.Target.PrincipalID != principal || current.PrincipalID != principal ||
		decision.Target.StandingAgentID != standing || current.StandingAgentID != standing || decision.Target.Original != current.Original ||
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
