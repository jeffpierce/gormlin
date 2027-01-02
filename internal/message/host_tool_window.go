package message

import (
	"context"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/contextbudget"
	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// noticeHostToolsWithheld names a request sent without Gormlin's tools.
// The request may still fail; this notice does not assert that a reply arrived.
// The NOTICE- prefix is rendered by layoutTranscriptPresentation.ts.
const noticeHostToolsWithheld = "NOTICE-HOST-TOOLS-WITHHELD"

func contextToolEstimate(job *dispatchJob) int64 {
	return seam.EstimateToolDefinitionTokens(job.advertisedDefinitions())
}

// deliveredToolTokens is the host tool cost preparation counts for a request
// budgeted against window: the catalog's estimate, or zero when the adapter
// leaves the tools out of a window that size (seam.HostToolWindowPolicy), so
// a small Ollama window is never compacted for tools that are not sent.
func (job *dispatchJob) deliveredToolTokens(window int64) (delivered, catalog int64) {
	catalog = contextToolEstimate(job)
	return toolTokensForWindow(job.hostToolPolicy, catalog, window), catalog
}

// Only Ollama currently withholds tools. Estimates have a route identity,
// not a live adapter; preparation takes the policy from the adapter itself.
func estimatedToolTokens(routeType seam.OpaqueID, mode seam.ExecutionMode, catalog, window int64) int64 {
	return toolTokensForWindow(provider.HostToolWindowPolicyForRoute(routeType, mode), catalog, window)
}

func toolTokensForWindow(policy seam.HostToolWindowPolicy, catalog, window int64) int64 {
	if policy != nil && catalog > 0 && window > 0 && !policy.HostToolsFit(catalog, window) {
		return 0
	}
	return catalog
}

// preparedContextBudget is what the adapter's receipt shows as the window
// this request was budgeted against.
func preparedContextBudget(window int64, budget contextbudget.Budget, m seam.ContextWindowMeasurement,
	delivered, catalog int64) *seam.DispatchContextBudget {
	source := m.WindowSource
	if source == "" {
		source = "resolved_before_any_measurement"
	}
	out := &seam.DispatchContextBudget{WindowTokens: window, WindowSource: source,
		HostToolTokens: catalog, HostToolsPredictedWithheld: catalog > 0 && delivered == 0}
	if budget.Viable {
		out.UsableTokens = budget.UsableTokens
	}
	return out
}

// contextKeepTail is the estimate a prepared request (without tools) may keep
// once compaction runs (contextplan.Prepare summarizes committed history and
// closed tool rounds until the rest is within it): a quarter of the window,
// but never more than the fit budget leaves after the host tools and the
// summary. Otherwise a window where the tools are a large share (a
// 65,536-token Ollama window holding 16k tokens of tools) could never fit its
// compacted request and every compaction would fail.
func contextKeepTail(window int64, budget contextbudget.Budget, toolTokens int64) int64 {
	fit := window
	if budget.Viable {
		fit = budget.UsableTokens
	}
	room := fit - toolTokens - min(int64(8192), window/10)
	if room <= 0 {
		return 0
	}
	return min(window/4, room*7/8)
}

// noteHostToolsWithheld shows the operator, once per conversation, model,
// window and catalog size, that the adapter sent requests without Gormlin's
// tools because the model's context window cannot hold them, with the
// numbers and the remedy. Every request it happens on is a WARN.
func (a *Authority) noteHostToolsWithheld(ctx context.Context, job *dispatchJob, req seam.DispatchRequest, outcome seam.DispatchOutcome) {
	withheld := outcome.HostToolsWithheld
	if req.Purpose != "" || withheld == nil || withheld.Notice == "" || job == nil || job.op == nil {
		return
	}
	key := fmt.Sprintf("host-tools-withheld:%s:%s:%d:%d", job.cmd.ConversationID, req.Binding.VendorModelID,
		withheld.WindowTokens, withheld.ToolTokens)
	receipt := a.recordContextNotice(ctx, job, noticeHostToolsWithheld, withheld.Notice, key)
	a.logWith(job.op.operationID, job.op.traceID).Warn("message: host tools withheld",
		"conversation_id", job.cmd.ConversationID, "config_revision", job.op.configRevision.String(),
		"model", req.Binding.VendorModelID, "route_instance_id", req.Binding.RouteInstanceID,
		"usage_attempt_id", job.currentUsageAttemptID, "tool_tokens", withheld.ToolTokens,
		"window_tokens", withheld.WindowTokens, "required_window_tokens", withheld.RequiredWindowTokens,
		"notice_recorded", receipt.recorded, "notice_store", receipt.store, "notice_cause", receipt.cause,
		"consequence", "the request was sent without Gormlin's tools; this does not confirm a reply")
}
