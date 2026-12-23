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
func (a *Authority) newToolLoad(op *opState, defs []seam.ToolDefinition, origin *seam.AcceptedOrigin) *toolload.Set {
	producer := ""
	if origin != nil && origin.Work != nil {
		producer = origin.Work.Producer.Kind
	}
	set := toolload.New(defs, initialToolLoads(producer, defs)...)
	log := a.logWith(op.operationID, op.traceID)
	names := make([]string, len(defs))
	for i, d := range defs {
		names[i] = d.Name
	}
	if set == nil {
		log.Info("message: deferred tool loading not used",
			"decision_point", "tool_deferral", "decision", "none_deferred", "admitted_tools", len(defs), "admitted_names", strings.Join(names, ","))
		return nil
	}
	deferred := set.DeferredNames()
	log.Info("message: deferred tool loading enabled",
		"decision_point", "tool_deferral", "decision", "deferred", "admitted_tools", len(defs),
		"always_loaded", len(defs)-len(deferred), "initially_loaded", strings.Join(set.InitiallyLoaded(), ","),
		"initial_load_reasons", set.InitialLoadReasons(), "deferred_tools", strings.Join(deferred, ","), "admitted_names", strings.Join(names, ","))
	return set
}

// initialToolLoads names the deferrable tools the host advertises from the
// first request of work from this producer: a Jobs task worker starts with
// dag and task_complete loaded, and any operation that may run exec starts with jobs loaded,
// because a foreground command's result points at jobs action=output for the
// output it leaves out (a cut preview, a gap, an unverified tail). That route
// must not need a tool_search first. The send path and the next-request
// estimate both use it, so the estimate counts the same schemas the request
// will carry.
func initialToolLoads(producerKind string, defs []seam.ToolDefinition) []toolload.InitialLoad {
	var loads []toolload.InitialLoad
	if producerKind == seam.DAGRunWorkProducerKind {
		loads = append(loads, toolload.InitialLoad{Name: "dag", Reason: "jobs_task_worker"},
			toolload.InitialLoad{Name: seam.TaskCompleteTool, Reason: "jobs_task_worker"})
	}
	if admitted(defs, "exec") && admitted(defs, "jobs") {
		loads = append(loads, toolload.InitialLoad{Name: "jobs", Reason: "exec_output_route"})
	}
	return loads
}

func admitted(defs []seam.ToolDefinition, name string) bool {
	for _, def := range defs {
		if def.Name == name {
			return true
		}
	}
	return false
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
// operation's loader; every other call goes to the registry as before. The
// loader's decision is recorded on the call's unit event (toolcall_unit.go),
// never as a line of its own.
func (p ToolLoopParams) runCall(ctx context.Context, call tools.ToolCall, _ int) (tools.ToolResult, error) {
	if p.Loader == nil {
		return p.Registry.Run(withWaitSubject(ctx, call), call)
	}
	unit := diag.UnitFrom(ctx)
	if call.Name == toolload.SearchToolName {
		outcome, err := p.Loader.Search(call.Arguments)
		if err != nil {
			unit.Set("tool_search_decision", "refused")
			return tools.ToolResult{ToolCallID: call.ID, Content: err.Error(), IsError: true, Failure: &tools.Failure{
				Kind: tools.FailureTool, Cause: seam.Cause{Source: "internal/toolload.Set", Type: "tool_search_refused", Detail: err.Error()}}}, nil
		}
		result := p.Loader.Result(call.ID, outcome)
		unit.Set("tool_search_decision", searchDecision(outcome))
		unit.Set("query_chars", len(outcome.Query))
		unit.Set("limit", outcome.Limit)
		unit.Set("loaded_now", strings.Join(outcome.Matched, ","))
		unit.Set("not_deferred", strings.Join(outcome.Missing, ","))
		unit.Set("loaded_total", strings.Join(p.Loader.Loaded(), ","))
		return tools.ToolResult{ToolCallID: call.ID, Content: toolload.SearchToolName + " resolved " + outcome.Query, Canonical: &result}, nil
	}
	if p.Loader.IsDeferred(call.Name) && !p.Loader.IsLoaded(call.Name) {
		// Not refused: an Anthropic route keeps tools it loaded in an earlier
		// turn through tool_reference history, which this operation never saw.
		unit.Set("tool_search_decision", "run_unloaded_deferred")
	}
	return p.Registry.Run(withWaitSubject(ctx, call), call)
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
	turn := &seam.DeferredToolsTurn{Loaded: job.toolLoad.Loaded(), AlwaysLoaded: []string{}, NotLoaded: []string{},
		InitiallyLoaded: job.toolLoad.InitiallyLoaded(), InitialLoadReasons: job.toolLoad.InitialLoadReasons()}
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
