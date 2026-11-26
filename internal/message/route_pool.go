package message

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/routecost"
	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// RoutePoolSource resolves a pool reference at send time (routing.Pools): a
// saved pool by ID, or Auto built from its account route. An unusable
// reference is a *routing.RefError naming the cause. Decide asks the local
// decision model for the message's level; a failure is a *routing.DecideError.
type RoutePoolSource interface {
	Resolve(ctx context.Context, choice seam.RouteModelIntent) (routing.Pool, error)
	Decide(ctx context.Context, state routing.DecisionState) (routing.Verdict, error)
}

// RouteCostSource prices one message on Auto's candidate members
// (internal/routecost). A RoutePoolSource that also implements it makes Auto
// pick the cheapest model at or above the decided level.
type RouteCostSource = routing.CostSource

// poolStep is one fallback activation: member from could not run, so to took over.
type poolStep struct {
	from, to int
	reason   string
}

// poolPick is what one pooled send chose, kept to report it after acceptance.
type poolPick struct {
	pool     routing.Pool
	decision routing.Decision
	member   int
	effort   seam.ResolvedEffort
	steps    []poolStep
}

// poolEffort is the effort the chosen member asks for; nil-safe.
func (p *poolPick) poolEffort() seam.ResolvedEffort {
	if p == nil {
		return seam.ResolvedEffort{}
	}
	return p.effort
}

// selectRouteForSend runs just before selectCurrentRouteModel. A concrete
// choice goes straight through; a pool reference is resolved to one exact
// member first, and the member alone then goes through the same admission, so
// the chooser cannot bypass payer exactness.
func (a *Authority) selectRouteForSend(ctx context.Context, cmd *seam.SendCommand, revision seam.ConfigRevision,
	settings seam.GeneralSettings, operationID, traceID seam.OpaqueID) (currentRouteSelection, *poolPick) {
	if !cmd.RouteModel.IsPool() {
		return a.selectCurrentRouteModel(ctx, *cmd, revision, settings), nil
	}
	log := a.log.With(seam.LogKeyModule, string(seam.ModuleRouting),
		seam.LogKeyOperationID, string(operationID), seam.LogKeyTraceID, string(traceID))
	fail := func(cause, message string) (currentRouteSelection, *poolPick) {
		typed := poolRefusal(cause, message)
		log.Info("routing: pool unusable", "receipt", true, "effect", "the send is refused and the chat says why", "decision_point", "route_choice",
			"pool_id", cmd.RouteModel.PoolID, "account_id", cmd.RouteModel.AccountID, "route_instance_id", cmd.RouteModel.RouteInstanceID,
			"cause", cause, "config_revision", revision)
		return currentRouteSelection{revision: revision, settings: settings, failure: &typed}, nil
	}
	if a.routePools == nil {
		return fail("route_pool_unavailable", "Route pools are unavailable, so this pool choice cannot be resolved.")
	}
	source := a.routePools
	if binder, ok := source.(interface {
		Bind(context.Context) (*routing.Pools, error)
	}); ok {
		bound, err := binder.Bind(ctx)
		if err != nil {
			if refusal, ok := err.(*routing.RefError); ok {
				return fail(refusal.Cause, refusal.Message)
			}
			return fail("route_pool_unreadable", "Route configuration could not be read.")
		}
		source = bound
	}
	pool, err := source.Resolve(ctx, *cmd.RouteModel)
	if err != nil {
		var refusal *routing.RefError
		if errors.As(err, &refusal) {
			return fail(refusal.Cause, refusal.Message)
		}
		return fail("route_pool_unreadable", "The route pool could not be read.")
	}
	state := routing.StateFrom(*cmd)
	verdict, err := source.Decide(ctx, state)
	if err != nil {
		return a.decisionFailed(cmd, pool, state, verdict, err, revision, settings, log)
	}
	noImage := func(i int) bool { return a.memberReportsNoImage(ctx, revision, pool, i, log) }
	chatEffort := routing.ChatEffort(verdict.Level, verdict.Effort)
	if chatEffort != verdict.Effort {
		log.Info("routing: chat effort floor applied", "receipt", true, "decision_point", "route_choice", "pool_id", pool.ID,
			"level", verdict.Level, "effort_judged", verdict.Effort, "effort", chatEffort, "rule", routing.ChatEffortFloorRule)
	}
	priced := routing.Priced{ConversationID: cmd.ConversationID, Pending: routecost.PendingFromContent(cmd.Input)}
	if costs, ok := a.routePools.(RouteCostSource); ok {
		priced.Costs = costs
		priced.Windows = a.candidateWindows(ctx, cmd, revision, settings, pool, log)
	}
	decision, err := routing.PickPriced(ctx, pool, verdict.Level, chatEffort, state.ImageCount, noImage, priced)
	if err != nil {
		return fail("route_pool_empty", "The selected route pool has no members.")
	}
	routing.LogChoice(ctx, log, "route_choice", pool, decision, verdict, state, revision.String())
	pick := &poolPick{pool: pool, decision: decision}
	poolChoice := *cmd.RouteModel
	cmd.ChosenFromPool = &poolChoice
	var last currentRouteSelection
	for n, idx := range decision.Order {
		member := pool.Members[idx]
		pick.member = idx
		pick.effort = routing.EffortAsResolved(member, decision.JudgedEffort)
		route := member.Route
		cmd.RouteModel, cmd.ExecutionMode = &route, route.ExecutionMode
		last = a.selectCurrentRouteModel(ctx, *cmd, revision, settings)
		if last.settingsErr != nil {
			// Every member needs current general settings. Send reports the
			// read failure and releases any lease already acquired.
			return last, pick
		}
		reason := a.memberBlock(&last)
		if reason == "" {
			return last, pick
		}
		typed := memberFailure(pool, idx, last.failure, reason)
		last.failure = &typed
		log.Log(ctx, warnWhen(memberDependencyProblem(&last, reason) && !(pool.FallbackEnabled() && n < len(decision.Order)-1)), "routing: member cannot run", "receipt", true,
			"effect", memberEffect(pool, n, len(decision.Order)), "decision_point", "route_choice", "pool", pool.Name,
			"member_index", idx, "vendor_model_id", member.Route.VendorModelID, "account_id", member.Route.AccountID,
			"reason", reason, "fallback_enabled", pool.FallbackEnabled())
		if !pool.FallbackEnabled() || n == len(decision.Order)-1 || ctx.Err() != nil {
			return last, pick
		}
		next := decision.Order[n+1]
		pick.steps = append(pick.steps, poolStep{from: idx, to: next, reason: reason})
		log.Warn("routing: fallback activated", "receipt", true, "decision_point", "route_fallback", "pool", pool.Name,
			"from_member", idx, "to_member", next, "to_vendor_model_id", pool.Members[next].Route.VendorModelID,
			"to_account_id", pool.Members[next].Route.AccountID, "reason", reason)
	}
	return last, pick
}

// memberBlock names why the selected member cannot run, or "" when it can. An
// admission failure covers sign-out, revoked or unavailable credentials and
// stale routes; an unexpired pacer cooldown covers a rate-limited route. The
// leased provider is released when the member is blocked.
func (a *Authority) memberBlock(sel *currentRouteSelection) string {
	if sel.failure != nil {
		sel.provider.release()
		sel.provider, sel.choice = providerSnapshot{}, nil
		cause := sel.failure.UnderlyingCause.Type
		if cause == "" {
			cause = string(sel.failure.Code)
		}
		return cause
	}
	if until, cause, cooling := a.requestPacer.coolingUntil(providerKey(sel.binding)); cooling {
		sel.provider.release()
		sel.provider, sel.choice = providerSnapshot{}, nil
		if cause == "" {
			cause = "cooldown"
		}
		return fmt.Sprintf("provider_cooldown:%s:retry_in_%ds", cause, int(time.Until(until).Seconds())+1)
	}
	return ""
}

// memberReportsNoImage reads the member's observed modalities; unknown is not "no".
func (a *Authority) memberReportsNoImage(ctx context.Context, revision seam.ConfigRevision, pool routing.Pool, i int, log *slog.Logger) bool {
	if a.readRouteModelChoice == nil {
		return false
	}
	choice, _, failure := a.readRouteModelChoice(ctx, revision, pool.Members[i].Route)
	if failure != nil {
		log.Debug("routing: member modalities unread", "pool", pool.Name, "member_index", i, "cause", failure.UnderlyingCause.Type)
		return false
	}
	return modelReportsNoImageInput(&choice)
}
