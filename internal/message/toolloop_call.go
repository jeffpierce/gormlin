package message

// toolloop_call.go provides the shared host-event locking used by one tool
// call's unit, whether the surrounding batch is serial or parallel.

import "github.com/jeffpierce/gormlin/internal/tools"

// toolCallExecution is one finished call, held in call order until the batch
// assembles its parts (toolloop_batch.go).
type toolCallExecution struct {
	call         tools.ToolCall
	result       tools.ToolResult
	retentionErr error
}

// retainToolCompleted prepares and retains one call's tool.completed frame.
// Sequence assignment and retention share the sink's host-event lock so calls
// finishing together cannot claim the same sequence number.
func (p ToolLoopParams) retainToolCompleted(call tools.ToolCall, result tools.ToolResult) (tools.ToolResult, bool, error) {
	p.Sink.seqMu.Lock()
	defer p.Sink.seqMu.Unlock()
	result, event, oversize := prepareToolCompleted(p.Sink, p.MessageID, call, result)
	return result, oversize, p.Sink.emitPrepared(event)
}

// emitToolStartedOrdered emits one call's tool.started frame under the same
// host-event lock, so a batch's started frames carry consecutive sequences.
func (p ToolLoopParams) emitToolStartedOrdered(call tools.ToolCall) error {
	p.Sink.seqMu.Lock()
	defer p.Sink.seqMu.Unlock()
	return emitToolStarted(p.Sink, p.MessageID, call)
}
