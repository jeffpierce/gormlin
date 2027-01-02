package message

import (
	"context"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/contextplan"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// resolveContextPreparation gives non-native preparation ONE measurement and
// ONE raw window, shared by the keyframe, the automatic decision, summary
// chunk sizing and the fit check, so they cannot drift from the meter:
//   - an observed or estimated measurement brings its own resolved window;
//   - a measurement without usage becomes Gormlin's local estimate of the
//     prepared request against the target's window from the shared order
//     (contextbudget.ResolveWindow), so compaction never waits for the
//     provider to reject the request. A brand-new conversation keeps its
//     "no request yet" reading: there is nothing to compact.
//
// observed is the route-inventory window evidence the checkpoint records,
// when the inventory supplied one.
func (a *Authority) resolveContextPreparation(ctx context.Context, job *dispatchJob, req, projected seam.DispatchRequest,
	m seam.ContextWindowMeasurement, checkpoint *seam.ContextCheckpoint) (seam.ContextWindowMeasurement, int64, *seam.UsageModelWindow) {
	var configured *int64
	full := false
	if req.RequestSettings != nil {
		configured, full = req.RequestSettings.ContextWindowTokens, req.RequestSettings.FullInputWindow
	}
	resolved, observed := a.preparationWindow(ctx, req, configured, full)
	// A failed/incomplete request may still have qualified window evidence.
	// Use it for preparation even when no input count could be retained.
	if m.WindowEvidence != nil && m.WindowTokens != nil && *m.WindowTokens > 0 {
		resolved.Tokens, resolved.Source, resolved.Reason = *m.WindowTokens, m.WindowSource, m.WindowSourceReason
		if m.WindowModelLimitTokens != nil {
			resolved.ModelLimit = *m.WindowModelLimitTokens
		}
	}
	if m.HasUsage() && m.WindowTokens != nil && *m.WindowTokens > 0 {
		if m.CountsOtherModel() {
			limit := contextbudget.LimitWindow(*m.WindowTokens, configured)
			return a.replaceOtherModelCount(job, projected, m, limit), limit, observed
		}
		if order := a.checkpointOrder(job, m, checkpoint, "preparation"); order.Predates {
			// The last counted request ran before this chat was compacted, so its
			// count is the old, larger context. Count the prepared request (saved
			// summary plus what came after) against the same window instead.
			tools, _ := job.deliveredToolTokens(contextbudget.LimitWindow(*m.WindowTokens, configured))
			estimate := contextplan.Estimate(withStandingWindow(projected, contextbudget.LimitWindow(*m.WindowTokens, configured))) + tools
			stale := m
			m.Status, m.MeasurementSource, m.Reason = seam.ContextStatusEstimated, seam.ContextMeasurementLocalEstimate, ReasonObservationPredatesCheckpoint
			m.InputTokens, m.AttemptID, m.ObservedAt = &estimate, "", nil
			a.log.Info("message.context_measurement_after_compaction", "module", "message", "receipt", true,
				"operation_id", job.op.operationID, "trace_id", job.op.traceID, "conversation_id", job.cmd.ConversationID,
				"checkpoint_id", checkpoint.ID, "checkpoint_created_at", checkpoint.CreatedAt,
				"stale_usage_attempt_id", stale.AttemptID, "stale_usage_observed_at", stale.ObservedAt,
				"stale_input_tokens", observedCounterValue(stale.InputTokens), "estimated_input_tokens", estimate,
				"window_tokens", observedCounterValue(m.WindowTokens), "order_basis", order.Basis,
				"stale_generation", order.AttemptGeneration, "covered_generation", order.CoveredGeneration,
				"stale_dispatch_ordinal", order.AttemptOrdinal, "summary_dispatch_ordinal", order.SummaryOrdinal,
				"effect", "keyframe and compaction decision use the estimate of the compacted request")
		}
		return m, contextbudget.LimitWindow(*m.WindowTokens, configured), observed
	}
	if !m.HasUsage() && !freshConversation(req.History, m) {
		tools, _ := job.deliveredToolTokens(contextbudget.LimitWindow(resolved.Tokens, configured))
		estimate := contextplan.Estimate(withStandingWindow(projected, contextbudget.LimitWindow(resolved.Tokens, configured))) + tools
		local := m
		local.Status, local.MeasurementSource = seam.ContextStatusEstimated, seam.ContextMeasurementLocalEstimate
		local.InputTokens, local.ModelID, local.AttemptID, local.ObservedAt = &estimate, req.Binding.VendorModelID, "", nil
		resolved.Apply(&local)
		m = contextbudget.ApplyContextBudget(local, requestContextBudget(job, req))
	}
	return m, contextbudget.LimitWindow(resolved.Tokens, configured), observed
}

// preparationWindow resolves the target's raw window through the shared order
// when no measurement carries one; full is the accepted account opt-in past a
// long-context price tier.
func (a *Authority) preparationWindow(ctx context.Context, req seam.DispatchRequest,
	configured *int64, full bool) (contextbudget.Window, *seam.UsageModelWindow) {
	in := contextbudget.WindowInput{RouteTypeID: string(req.Binding.RouteTypeID), VendorModelID: req.Binding.VendorModelID,
		ProviderSource: seam.ContextWindowSourceRouteInventory, MissingReason: "model_inventory_unavailable",
		Configured: configured, FullInputWindow: full}
	var observed *seam.UsageModelWindow
	if req.RouteModel != nil {
		in.RouteTypeID, in.VendorModelID = string(req.RouteModel.RouteTypeID), req.RouteModel.VendorModelID
		in.MissingReason = "route_inventory_unavailable"
		if a.readModelWindow != nil {
			readCtx, cancel := context.WithTimeout(ctx, time.Second)
			window, reason := a.readModelWindow(readCtx, *req.RouteModel)
			cancel()
			switch {
			case reason == "" && window != nil && window.InputTokenLimit > 0:
				in.Provider, observed = window.InputTokenLimit, window
			case reason != "":
				in.MissingReason = reason
			default:
				in.MissingReason = "model_input_limit_unavailable"
			}
		}
	}
	return contextbudget.ResolveWindow(in), observed
}

// ReasonObservationPredatesCheckpoint marks a reading whose provider count came
// from a request made before the conversation's newest saved summary. The
// keyframe, the automatic decision and the Chat meter all replace it with an
// estimate of the compacted request rather than show the old size as current.
const ReasonObservationPredatesCheckpoint = "request_observation_predates_checkpoint"

func freshConversation(history seam.Transcript, m seam.ContextWindowMeasurement) bool {
	return m.Reason == "no_request_observed" && len(history.Entries) == 0 &&
		(history.Recovery == nil || history.Recovery.Previous == nil)
}

// logContextBudgetNotViable replaces a silent Debug skip. With the reserve
// capped at half the window this needs an invalid policy or an empty window;
// automatic compaction is then off for this request, so the receipt is WARN.
func (a *Authority) logContextBudgetNotViable(job *dispatchJob, m seam.ContextWindowMeasurement,
	window int64, budget contextbudget.Budget) {
	a.log.Warn("message.context_preparation_decision", "module", "message", "receipt", true,
		"operation_id", job.op.operationID, "trace_id", job.op.traceID,
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision,
		"status", m.Status, "measurement_source", m.MeasurementSource, "measurement_reason", m.Reason,
		"input_tokens", observedCounterValue(m.InputTokens), "window_tokens", window,
		"reserve_tokens", budget.ReplyReserveTokens, "usable_tokens", budget.UsableTokens,
		"window_source", m.WindowSource, "window_source_reason", m.WindowSourceReason, "model_id", m.ModelID,
		"window_full_source", windowFullSource(m), "window_choice", m.WindowChoice,
		"automatic_summary", false, "reason", "context_budget_not_viable",
		"detail", "automatic compaction is off for this request: the context policy leaves no usable budget")
}

// contextWindowWarnings bounds the once-per-conversation+model warning set.
var contextWindowWarnings = struct {
	sync.Mutex
	seen map[string]struct{}
}{seen: map[string]struct{}{}}

const contextWindowWarningLimit = 4096

func firstContextWindowWarning(key string) bool {
	contextWindowWarnings.Lock()
	defer contextWindowWarnings.Unlock()
	if _, seen := contextWindowWarnings.seen[key]; seen {
		return false
	}
	if len(contextWindowWarnings.seen) >= contextWindowWarningLimit {
		contextWindowWarnings.seen = map[string]struct{}{}
	}
	contextWindowWarnings.seen[key] = struct{}{}
	return true
}

// warnContextWindow makes degraded budgets loud, once per conversation, model
// and cause per process: Gormlin's default window (no provider-reported,
// documented or configured window) and a reserve capped at half a small
// window. The meter shows the same facts on screen.
func (a *Authority) warnContextWindow(job *dispatchJob, m seam.ContextWindowMeasurement) {
	if job == nil || job.op == nil {
		return
	}
	scope := string(job.cmd.ConversationID) + "\x00" + m.ModelID
	if m.WindowSource == seam.ContextWindowSourceGormlinDefault &&
		firstContextWindowWarning("default\x00"+scope+"\x00"+m.WindowSourceReason) {
		a.log.Warn("message.context_window_default", "module", "message",
			"operation_id", job.op.operationID, "trace_id", job.op.traceID,
			"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision,
			"model_id", m.ModelID, "window_tokens", observedCounterValue(m.WindowTokens),
			"usable_tokens", observedCounterValue(m.UsableTokens), "window_source_reason", m.WindowSourceReason,
			"detail", "no provider-reported, documented or configured window; compacting at Gormlin's default window")
	}
	if m.BudgetReason == contextbudget.ReserveCappedReason && firstContextWindowWarning("capped\x00"+scope) {
		a.log.Warn("message.context_reserve_capped", "module", "message",
			"operation_id", job.op.operationID, "trace_id", job.op.traceID,
			"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision,
			"model_id", m.ModelID, "window_tokens", observedCounterValue(m.WindowTokens),
			"configured_window_tokens", observedCounterValue(m.ConfiguredWindowTokens),
			"reserve_tokens", observedCounterValue(m.ReserveTokens), "usable_tokens", observedCounterValue(m.UsableTokens),
			"window_source", m.WindowSource,
			"detail", "reserve capped at half the window so automatic compaction keeps a usable budget")
	}
}
