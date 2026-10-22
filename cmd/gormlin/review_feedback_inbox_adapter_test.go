package main

import (
	"context"
	"encoding/json"
	"errors"
	"sync"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type feedbackInboxAdapter struct {
	mu       sync.Mutex
	calls    map[seam.OpaqueID]int
	feedback seam.OpaqueID
	boundary chan struct{}
	release  chan struct{}
}

func (*feedbackInboxAdapter) BindingID() seam.OpaqueID { return "" }

func (a *feedbackInboxAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	dispatchObserver, ok := req.UsageObserver.(seam.UsageDispatchObserver)
	if !ok {
		return seam.DispatchOutcome{}, errors.New("controlled adapter missing usage dispatch observer")
	}
	if err := dispatchObserver.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	a.mu.Lock()
	if a.calls == nil {
		a.calls = map[seam.OpaqueID]int{}
	}
	call := a.calls[req.Command.Envelope.OperationID]
	a.calls[req.Command.Envelope.OperationID]++
	feedback := a.feedback
	a.mu.Unlock()
	if call == 1 && a.boundary != nil {
		close(a.boundary)
		select {
		case <-a.release:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
	}
	content := seam.TextContent("Controlled local review observation")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	started := true
	out := seam.DispatchOutcome{Started: &started, TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content}
	if call == 1 && a.boundary == nil || call == 3 {
		out.StopReason = seam.StopReasonEndTurn
		return out, nil
	}
	name := "review"
	args := map[string]any{"action": "publish", "intent": "Controlled review inbox continuation", "paths": []string{"observed.txt"}}
	if call == 1 {
		name, args = "controlled_boundary", map[string]any{}
	} else if feedback != "" {
		args["feedback_item_id"] = feedback
	}
	encoded, _ := json.Marshal(args)
	toolCall := seam.ToolCall{ID: seam.NewOpaqueID(), Name: name, Arguments: encoded}
	content.Blocks = append(content.Blocks, seam.ContentBlock{Type: seam.ContentBlockToolUse, ToolCall: &toolCall})
	out.AssistantContent = &content
	out.StopReason = seam.StopReasonToolUse
	out.ToolCalls = []seam.ToolCall{toolCall}
	return out, nil
}
