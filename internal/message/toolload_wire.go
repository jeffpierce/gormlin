package message

import (
	"context"
	"strings"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// newToolLoad splits the operation's admitted tools into the always-loaded core
// and the deferred rest (DESIGN 6.7). It returns nil, and says so, when the
// role admits nothing that could be deferred.
func (a *Authority) newToolLoad(op *opState, defs []seam.ToolDefinition) *toolload.Set {
	set := toolload.New(defs)
	log := a.logWith(op.operationID, op.traceID)
	names := make([]string, len(defs))
	for i, d := range defs {
		names[i] = d.Name
	}
	if set == nil {
		log.Info("message: deferred tool loading not used", "receipt", true, "module", string(seam.ModuleMessage),
			"decision_point", "tool_deferral", "decision", "none_deferred", "admitted_tools", len(defs), "admitted_names", strings.Join(names, ","))
		return nil
	}
	deferred := set.DeferredNames()
	log.Info("message: deferred tool loading enabled", "receipt", true, "module", string(seam.ModuleMessage),
		"decision_point", "tool_deferral", "decision", "deferred", "admitted_tools", len(defs),
		"always_loaded", len(defs)-len(deferred), "deferred_tools", strings.Join(deferred, ","), "admitted_names", strings.Join(names, ","))
	return set
}

// advertisedDefinitions is what a provider request carries for this operation
// right now: the always-loaded tools, tool_search, and the tools loaded so far.
func (job *dispatchJob) advertisedDefinitions() []seam.ToolDefinition {
	if job.toolLoad == nil {
		return job.hostDefinitions
	}
	control := &seam.HostToolControl{Definitions: job.hostDefinitions, Deferral: job.toolLoad.Deferral()}
	defs, _ := control.Advertised(false)
	return defs
}

// runCall executes one provider tool call. tool_search is answered by the
// operation's loader; every other call goes to the registry as before.
func (p ToolLoopParams) runCall(ctx context.Context, call tools.ToolCall, iteration int) (tools.ToolResult, error) {
	if p.Loader == nil {
		return p.Registry.Run(ctx, call)
	}
	log := diag.Receipt(p.Log)
	if call.Name == toolload.SearchToolName {
		outcome, err := p.Loader.Search(call.Arguments)
		if err != nil {
			log.InfoContext(ctx, "message: tool_search refused", "module", string(seam.ModuleMessage),
				seam.LogKeyOperationID, string(p.OperationID), "tool_call_id", call.ID, "decision_point", "tool_search",
				"decision", "refused", "cause", err.Error(), "iteration", iteration)
			return tools.ToolResult{ToolCallID: call.ID, Content: err.Error(), IsError: true}, nil
		}
		result := p.Loader.Result(call.ID, outcome)
		log.InfoContext(ctx, "message: tool_search resolved", "module", string(seam.ModuleMessage),
			seam.LogKeyOperationID, string(p.OperationID), "tool_call_id", call.ID, "decision_point", "tool_search",
			"decision", searchDecision(outcome), "query_chars", len(outcome.Query), "limit", outcome.Limit,
			"loaded_now", strings.Join(outcome.Matched, ","), "not_deferred", strings.Join(outcome.Missing, ","),
			"loaded_total", strings.Join(p.Loader.Loaded(), ","), "iteration", iteration)
		return tools.ToolResult{ToolCallID: call.ID, Content: toolload.SearchToolName + " resolved " + outcome.Query, Canonical: &result}, nil
	}
	if p.Loader.IsDeferred(call.Name) && !p.Loader.IsLoaded(call.Name) {
		// Not refused: an Anthropic route keeps tools it loaded in an earlier
		// turn through tool_reference history, which this operation never saw.
		log.InfoContext(ctx, "message: deferred tool called without a tool_search in this operation",
			"module", string(seam.ModuleMessage), seam.LogKeyOperationID, string(p.OperationID), "tool_call_id", call.ID,
			"decision_point", "tool_search", "decision", "run_unloaded_deferred", "tool", call.Name, "iteration", iteration)
	}
	return p.Registry.Run(ctx, call)
}

func searchDecision(o toolload.Outcome) string {
	if len(o.Matched) == 0 {
		return "no_match"
	}
	return "loaded"
}

// deferredToolsTurn is the operation's tool list for the committed result: nil
// when nothing was deferred.
func (job *dispatchJob) deferredToolsTurn() *seam.DeferredToolsTurn {
	if job.toolLoad == nil {
		return nil
	}
	turn := &seam.DeferredToolsTurn{Loaded: job.toolLoad.Loaded(), AlwaysLoaded: []string{}, NotLoaded: []string{}}
	for _, def := range job.hostDefinitions {
		switch {
		case !job.toolLoad.IsDeferred(def.Name):
			turn.AlwaysLoaded = append(turn.AlwaysLoaded, def.Name)
		case !job.toolLoad.IsLoaded(def.Name):
			turn.NotLoaded = append(turn.NotLoaded, def.Name)
		}
	}
	return turn
}
