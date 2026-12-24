package message

import (
	"context"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// maxToolPalaceLookups bounds the lookups one turn may have running, so a hung
// embedder does not collect one waiter per tool call.
const maxToolPalaceLookups = 4

// toolPalaceLookup is one batch's Palace lookup. found is written before done
// closes and read only after it.
type toolPalaceLookup struct {
	tools   string
	started time.Time
	done    chan struct{}
	found   seam.PalaceToolContext
}

// startToolPalaceLookup starts one Palace lookup for a batch of tool calls and
// returns at once: the calls never wait for it, and it cannot refuse them.
// deliverToolPalace takes what it finds.
func (a *Authority) startToolPalaceLookup(ctx context.Context, job *dispatchJob, calls []tools.ToolCall) {
	service, ok := a.palaceTurnContext.(seam.PalaceToolContextService)
	if !ok {
		return
	}
	log := a.logWith(job.op.operationID, job.op.traceID)
	if len(job.toolPalace) >= maxToolPalaceLookups {
		log.Debug("message: Palace lookup for a tool call not started", "decision_point", "palace_tool_context",
			"cause_type", "earlier_lookups_still_running", "running", len(job.toolPalace))
		return
	}
	acting := make([]tools.ToolCall, 0, len(calls))
	names := make([]string, 0, len(calls))
	for _, call := range calls {
		if call.Name != toolload.SearchToolName { // the loader's, not a registry tool with an action class
			acting, names = append(acting, call), append(names, safeToolLabel(call.Name))
		}
	}
	req := seam.PalaceTurnContextRequest{ConversationID: job.cmd.ConversationID, StandingAgentID: job.cmd.StandingAgentID,
		ConfigRevision: job.op.configRevision, WorkspaceRoot: job.op.workspaceRoot, PersonalDatabaseFailure: job.personalPalaceFailure,
		Database: automaticPalaceDatabase(job.agentDefinition, job.cmd.StandingAgentID)}
	lookup := &toolPalaceLookup{tools: strings.Join(names, ","), started: time.Now(), done: make(chan struct{})}
	job.toolPalace = append(job.toolPalace, lookup)
	a.activeWG.Add(1)
	go func() {
		defer a.activeWG.Done()
		defer close(lookup.done)
		defer func() {
			if recovered := recover(); recovered != nil {
				log.Error("message: Palace lookup for a tool call panicked", "decision_point", "palace_tool_context",
					"tools", lookup.tools, "cause", recovered, "effect", "the tool result goes to the model without Palace memories")
			}
		}()
		if req.Prompt = tools.PalaceCue(acting); req.Prompt == "" {
			return // only reads: nothing said about an action
		}
		found, err := service.LookupPalaceForTools(ctx, req)
		if err != nil {
			if ctx.Err() == nil {
				log.Info("message: Palace lookup for a tool call failed", "decision_point", "palace_tool_context", "tools", lookup.tools,
					"error", err.Error(), "effect", "the tool result goes to the model without Palace memories")
			}
			return
		}
		lookup.found = found
	}()
}

// deliverToolPalace adds what the finished lookups found to the request that
// carries the tool results. An unfinished one stays for the next tool result.
func (a *Authority) deliverToolPalace(job *dispatchJob, req *seam.DispatchRequest) {
	if job.keyframe == nil || !job.keyframe.sent || req.WorkingTurns == nil || len(req.WorkingTurns.Turns) == 0 {
		return
	}
	after := req.WorkingTurns.Turns[len(req.WorkingTurns.Turns)-1].Sequence
	var running []*toolPalaceLookup
	for _, lookup := range job.toolPalace {
		select {
		case <-lookup.done:
		default:
			running = append(running, lookup)
			continue
		}
		if lookup.found == nil {
			continue
		}
		text, shown := lookup.found.Show()
		if text == "" {
			continue
		}
		job.keyframe.appends = append(job.keyframe.appends, seam.HostPromptAppend{AfterSequence: after, Text: "\n\n" + text, ToolMemory: true})
		req.HostPromptAppends = cloneHostPromptAppends(job.keyframe.appends)
		for _, memory := range shown {
			a.logWith(job.op.operationID, job.op.traceID).Info("message: Palace memory shown with a tool result", "decision_point", "palace_tool_context",
				"conversation_id", job.cmd.ConversationID, "database", memory.Database, "memory_id", memory.MemoryID, "arm", memory.Arm,
				"tools", lookup.tools, "since_call_ms", time.Since(lookup.started).Milliseconds())
		}
	}
	job.toolPalace = running
}

// dropToolPalace forgets lookups no tool result is left to carry.
func (a *Authority) dropToolPalace(job *dispatchJob) {
	if len(job.toolPalace) > 0 {
		a.logWith(job.op.operationID, job.op.traceID).Debug("message: Palace lookups for tool calls dropped", "decision_point", "palace_tool_context",
			"conversation_id", job.cmd.ConversationID, "count", len(job.toolPalace), "cause_type", "turn_ended")
	}
	job.toolPalace = nil
}
