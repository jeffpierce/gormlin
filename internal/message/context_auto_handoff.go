package message

import (
	"context"
	"encoding/json"

	"github.com/jeffpierce/gormlin/internal/contextbrief"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// One ordinary provider round, with its normal prefix and tool catalog. Only
// the controlled call can reach the tool loop. A rejected tool comes back
// through preparation too; neither case gets another handoff attempt.
type handoffPhase uint8

const (
	handoffIdle handoffPhase = iota
	handoffRequested
	handoffRejected
	handoffSubmitted
)

func (a *Authority) requestAutoHandoff(ctx context.Context, job *dispatchJob, req seam.DispatchRequest, window int64) bool {
	if job.handoff != handoffIdle || job.contextOverflow != nil || req.Binding.ExecutionMode != seam.ExecutionModeOrdinary || a.requestContextRollover == nil || a.finishContextRollover == nil || a.toolRegistry == nil || job.cmd.Origin == nil || (job.cmd.Origin.Kind != seam.WriterKindLocalGUI && job.cmd.Origin.Kind != seam.WriterKindWork) || !admitted(job.hostDefinitions, "introspect") || !job.admitted.Allows("introspect", "compact_controlled") {
		return false
	}
	a.mu.Lock()
	slash := job.op.contextCompactionTrigger == "slash"
	a.mu.Unlock()
	if slash {
		return false
	}
	if set := job.toolLoad; set != nil && set.IsDeferred("introspect") && !set.IsLoaded("introspect") {
		if _, err := set.Search(json.RawMessage(`{"query":"select:introspect"}`)); err != nil {
			return false
		}
	}
	if delivered, _ := job.deliveredToolTokens(window); delivered == 0 {
		return false
	}
	job.handoff = handoffRequested
	a.openControlledCompactionCard(ctx, job, job.policyStream)
	return true
}

// Append only to this adapter view, after freezing the ordinary prefix. A
// failed handoff must not leave a live command in the resumed prompt.
func appendAutoHandoff(req *seam.DispatchRequest) {
	var after uint64
	if w := req.WorkingTurns; w != nil && len(w.Turns) > 0 {
		after = w.Turns[len(w.Turns)-1].Sequence
	}
	req.HostPromptAppends = append(cloneHostPromptAppends(req.HostPromptAppends), seam.HostPromptAppend{AfterSequence: after, Text: "\n\n[GORMLIN HOST: automatic compaction] Before any further work call only introspect action compact_controlled once. No prose or other calls. Write session_summary and the handoff (" + contextbrief.HeadingNames() + "). Preserve unanswered input verbatim as pending, current constraints, exact next action and full IDs of work in flight. Do not claim work or replies not yet delivered. Use the configured Palace route or your known session and handoff scope. The host continues from the handoff."})
}

type handoffSink struct{}

func (handoffSink) Emit(seam.StreamEvent) error { return nil }

func isHandoffCall(out seam.DispatchOutcome) bool {
	if out.StopReason != seam.StopReasonToolUse || len(out.ToolCalls) != 1 || out.ToolCalls[0].Name != "introspect" {
		return false
	}
	var args map[string]json.RawMessage
	var action string
	return json.Unmarshal(out.ToolCalls[0].Arguments, &args) == nil && json.Unmarshal(args["action"], &action) == nil && action == "compact_controlled"
}
