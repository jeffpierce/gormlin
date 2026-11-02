package bridge

import (
	"context"
	"errors"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const SchemaProviderTopologyRead = seam.ProviderTopologySchema

func init() {
	schemaTable[KindQuery][SchemaProviderTopologyRead] = struct{}{}
	schemaTable[KindReply][SchemaProviderTopologyRead] = struct{}{}
}

// A topology read observes host authorities only; it never admits provider work.
func (r *Router) routeProviderTopology(env Envelope, deps Deps, log *slog.Logger) {
	if deps.ProviderAdmin == nil {
		r.replyError(env, seam.CodeRouteUnavailable, "Provider settings are unavailable.", log)
		return
	}
	log.Info("provider topology read admitted", "lane", seam.LaneDiagnostic)
	ok, rejection := deps.Lanes.Submit(seam.LaneDiagnostic, env.CorrelationID, func(ctx context.Context) {
		ctx, cancel := context.WithTimeout(ctx, 5*time.Second)
		defer cancel()
		started := time.Now()
		view, err := deps.ProviderAdmin.ReadProviderTopology(ctx)
		if err != nil {
			code, message := seam.CodeRouteUnavailable, "Provider settings could not be read. Refresh to try again."
			if typedCode(err, seam.CodeRouteUnavailable) == seam.CodeConfigStale {
				code, message = seam.CodeConfigStale, "Configuration changed during this read. Refresh provider settings."
			}
			log.Warn("provider topology read rejected", "code", code, "cause_type", topologyCause(err), "duration_ms", time.Since(started).Milliseconds())
			r.replyError(env, code, message, log)
			return
		}
		enrichTopologyPlanCredits(ctx, deps.Usage, deps.Valuation, view.Accounts, time.Now())
		if log.Enabled(ctx, slog.LevelDebug) {
			for _, account := range view.Accounts {
				if account.PlanCredit == nil {
					continue
				}
				credit := account.PlanCredit
				log.Debug("usage.plan_credit.period", "module", "pricing", "operation_id", env.CorrelationID,
					"account_id", account.ID, "period_start", credit.PeriodStart, "period_end", credit.PeriodEnd,
					"estimated_spend", credit.EstimatedSpend, "credit", credit.CreditAmount, "attempt_count", credit.AttemptCount)
			}
		}
		kind, payload := OutboundWire(KindReply, env.SchemaVersion, env.CorrelationID, view)
		r.post(kind, payload, env.CorrelationID)
		log.Info("provider topology read completed", "duration_ms", time.Since(started).Milliseconds(),
			"config_revision", view.ConfigRevision, "runtime_revision", view.RuntimeRevision,
			"runtime_state", view.RuntimeState, "configured_bindings", len(view.Bindings),
			"runtime_bindings", len(view.RuntimeBindings), "holds", len(view.Holds))
	})
	if !ok {
		r.replyRejection(env, rejection, log)
	}
}

// Only causes from the host-owned reader reach diagnostic output.
func topologyCause(err error) string {
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.UnderlyingCause.Source != "provider-admin" {
		return "reader_unavailable"
	}
	switch typed.UnderlyingCause.Type {
	case "topology_dependencies_unavailable", "configuration_unavailable", "topology_context_cancelled",
		"provider_configuration_unavailable", "topology_capacity", "provider_target_join_unavailable", "topology_revision_changed":
		return typed.UnderlyingCause.Type
	default:
		return "reader_unavailable"
	}
}
