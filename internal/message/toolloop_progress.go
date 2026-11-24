package message

import (
	"context"
	"log/slog"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolprogress"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func (p ToolLoopParams) runCallWithProgress(ctx context.Context, call tools.ToolCall, iteration int, log *slog.Logger) (tools.ToolResult, error) {
	if call.ID == "" {
		return p.runCall(ctx, call, iteration)
	}
	var mailbox toolprogress.Mailbox
	type outcome struct {
		result     tools.ToolResult
		err        error
		panicValue any
	}
	done := make(chan outcome, 1)
	go func() {
		var finished outcome
		defer func() {
			finished.panicValue = recover()
			mailbox.Close()
			done <- finished
		}()
		finished.result, finished.err = p.runCall(toolprogress.Bind(ctx, &mailbox), call, iteration)
	}()

	ticker := time.NewTicker(toolprogress.SampleInterval)
	defer ticker.Stop()
	ticks, stopped := ticker.C, ctx.Done()
	for {
		select {
		case finished := <-done:
			if finished.panicValue != nil {
				panic(finished.panicValue)
			}
			return finished.result, finished.err
		case <-stopped:
			mailbox.Close()
			ticks, stopped = nil, nil
		case <-ticks:
			if err := p.emitCallProgress(ctx, call, &mailbox, log); err != nil {
				log.WarnContext(ctx, "message: tool progress stream failed",
					"tool_call_id", call.ID, "error", err, "effect", "progress disabled for this call")
				mailbox.Close()
				ticks = nil
			}
		}
	}
}

func (p ToolLoopParams) emitCallProgress(ctx context.Context, call tools.ToolCall, mailbox *toolprogress.Mailbox, log *slog.Logger) error {
	// A host status card may insert an event while the tool runs.
	p.Sink.seqMu.Lock()
	note := mailbox.Take(ctx, time.Now())
	if note == "" {
		p.Sink.seqMu.Unlock()
		return nil
	}
	sequence := nextSequence(p.Sink)
	err := p.Sink.Emit(seam.StreamEvent{
		Sequence: sequence, EventType: seam.StreamToolProgress, MessageID: p.MessageID,
		ProviderItemID: providerToolItemID(call),
		ToolEvent:      &seam.ToolStreamPayload{ToolCallID: seam.OpaqueID(call.ID), Note: note},
	})
	p.Sink.seqMu.Unlock()
	if err == nil {
		log.DebugContext(ctx, "message: tool progress streamed", "tool_call_id", call.ID, "sequence", sequence)
	}
	return err
}
