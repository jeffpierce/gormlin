package main

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestPolicyMessagePartialRestoreRetainsFinalWorkingTurn(t *testing.T) {
	f := newChildRouteObserver(t)
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	applyObserverOneRequestLimit(t, f)

	var toolCalls atomic.Int32
	f.registry.Register(tools.ToolDefinition{Name: "partial_restore_tool", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, tools.ToolCall) (string, error) {
			toolCalls.Add(1)
			return "retained restore tool result", nil
		})
	adapter := &partialRestoreAdapter{}
	f.adapter = adapter
	f.activate()
	choice, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(2), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	call := newPolicyMessageInvocation(t, f, choice)
	originalInput := messageContentText(call.command.Input)
	old := newPartialBoundaryAuthority(f, call)
	accepted, err := old.Send(f.ctx, call.command, call.sink)
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("initial message admission: accepted=%+v error=%v", accepted, err)
	}
	park := awaitPolicyMessagePark(t, f, endpoint.PrincipalID, accepted.OperationID)
	if park.State != "parked" || adapter.calls.Load() != 1 || toolCalls.Load() != 1 {
		t.Fatalf("second boundary did not park after the retained first round: park=%+v provider_calls=%d tool_calls=%d",
			park, adapter.calls.Load(), toolCalls.Load())
	}
	assertParkedDispatchRetained(t, f, accepted.OperationID)
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 0 || call.sink.errors.Load() != 0 {
		t.Fatalf("parked operation terminalized before restore: accepted=%d results=%d errors=%d",
			call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load())
	}
	old.Close()

	restored := newPartialBoundaryAuthority(f, call)
	defer restored.Close()
	if err = restored.RestorePolicyPark(f.ctx, accepted.OperationID, park.ParkID, call.sink); err != nil {
		t.Fatalf("restore original operation: %v", err)
	}
	controller, err := policypark.NewController(f.store, f.config, endpoint.PrincipalID, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	ruling, err := controller.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "partial-restore-send-once", Endpoint: endpoint}, ParkID: park.ParkID,
		Action: seam.PolicyParkSendOnce, ObservedConfigRevision: 2})
	if err != nil || ruling.State != "ready" {
		t.Fatalf("send-once ruling: receipt=%+v error=%v", ruling, err)
	}
	result := awaitPolicyMessageResult(t, call.sink)
	awaitMessageTerminal(t, call.terminal, accepted.OperationID)
	if result.OperationID != accepted.OperationID || result.Outcome != seam.OutcomeCompleted || result.Response == nil ||
		!strings.Contains(messageContentText(*result.Response), "restored final marker") {
		t.Fatalf("restored operation did not finish with the final provider result: operation=%s outcome=%s response=%+v",
			result.OperationID, result.Outcome, result.Response)
	}
	if result.WorkingTurns == nil || result.WorkingTurns.Revision != 3 || len(result.WorkingTurns.Turns) != 4 {
		t.Fatalf("completed result lost canonical partial working turns: working=%+v", result.WorkingTurns)
	}
	for i, turn := range result.WorkingTurns.Turns {
		if turn.Sequence != uint64(i) {
			t.Fatalf("working sequence is not contiguous at %d: %+v", i, turn)
		}
	}
	last := result.WorkingTurns.Turns[3]
	if last.Role != seam.WorkingTurnAssistant || !containsText(last.Content, "restored final marker") ||
		result.FinalAssistantReport == nil || result.FinalAssistantReport.Kind != seam.AssistantReportWorkingTurn ||
		result.FinalAssistantReport.WorkingTurnSequence == nil || *result.FinalAssistantReport.WorkingTurnSequence != 3 {
		t.Fatalf("final report does not select the retained final working turn: last=%+v report=%+v", last, result.FinalAssistantReport)
	}
	if !adapter.resumedWithToolResult.Load() || adapter.calls.Load() != 2 || toolCalls.Load() != 1 ||
		call.sink.accepted.Load() != 1 || call.sink.results.Load() != 1 || call.sink.errors.Load() != 0 {
		t.Fatalf("restore repeated earlier work or acceptance: provider_calls=%d tool_calls=%d accepted=%d results=%d errors=%d tool_result_seen=%t",
			adapter.calls.Load(), toolCalls.Load(), call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load(), adapter.resumedWithToolResult.Load())
	}
	acceptedEvent := <-call.sink.acceptedEvents
	if acceptedEvent.OperationID != accepted.OperationID || acceptedEvent.Input == nil || messageContentText(*acceptedEvent.Input) != originalInput {
		t.Fatalf("accepted input changed across restore: operation=%s input=%q", acceptedEvent.OperationID,
			messageContentText(*acceptedEvent.Input))
	}
	transcript, err := f.store.LoadTranscript(f.ctx, call.command.ConversationID)
	if err != nil || transcript.Conversation.Generation != call.command.ExpectedConversationGeneration+1 || len(transcript.Entries) != 1 {
		t.Fatalf("restore did not commit one original message: generation=%d entries=%d error=%v",
			transcript.Conversation.Generation, len(transcript.Entries), err)
	}
	entry := transcript.Entries[0]
	if entry.OperationID != accepted.OperationID || entry.WorkingTurns == nil || entry.WorkingTurns.Revision != 3 ||
		entry.FinalAssistantReport == nil || entry.FinalAssistantReport.WorkingTurnSequence == nil || *entry.FinalAssistantReport.WorkingTurnSequence != 3 {
		t.Fatalf("durable transcript does not match completed working journal: entry=%+v", entry)
	}
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var maxSequence int64
	if err = read.QueryRow(f.ctx, "SELECT COALESCE(MAX(sequence),0) FROM live_control_working_turns WHERE operation_id=?",
		string(accepted.OperationID)).Scan(&maxSequence); err != nil || maxSequence != 3 {
		t.Fatalf("durable working journal revision differs from result: max_sequence=%d error=%v", maxSequence, err)
	}
	if call.sink.accepted.Load() != 1 || adapter.calls.Load() != 2 || toolCalls.Load() != 1 {
		t.Fatalf("final operation counts changed: accepted=%d provider_calls=%d tool_calls=%d",
			call.sink.accepted.Load(), adapter.calls.Load(), toolCalls.Load())
	}
	t.Logf("operation=%s working_revision=%d turns=%d final_report_sequence=3 transcript_generation=%d accepted_once=true provider_dispatches=%d tool_calls=%d restored_tool_result_seen=true",
		accepted.OperationID, result.WorkingTurns.Revision, len(result.WorkingTurns.Turns), transcript.Conversation.Generation,
		adapter.calls.Load(), toolCalls.Load())
}

type partialRestoreAdapter struct {
	calls                 atomic.Int32
	resumedWithToolResult atomic.Bool
}

func (*partialRestoreAdapter) BindingID() seam.OpaqueID { return "" }
func (a *partialRestoreAdapter) Dispatch(ctx context.Context, request seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	call := a.calls.Add(1)
	if err := request.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	marker, ok := request.UsageObserver.(seam.UsageDispatchObserver)
	if !ok {
		return seam.DispatchOutcome{}, errors.New("dispatch observer does not expose dispatch start")
	}
	if err := marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if call == 1 {
		content := seam.TextContent("text before restore boundary")
		if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: request.Command.MessageID, Delta: &content}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		if err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: request.Command.MessageID, Terminal: true}); err != nil {
			return seam.DispatchOutcome{}, err
		}
		toolCall := seam.ToolCall{ID: "partial-restore-call", IDSource: seam.ToolCallIDProvider, Name: "partial_restore_tool",
			Arguments: json.RawMessage(`{}`), Index: 0}
		assistant := seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockText, Text: "text before restore boundary"},
			{Type: seam.ContentBlockToolUse, ToolCall: &toolCall}}}
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &assistant,
			StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{toolCall}}, nil
	}
	if call != 2 || !workingContainsToolResult(request.WorkingTurns, "partial-restore-call") {
		return seam.DispatchOutcome{}, errors.New("restored request did not retain the earlier tool result")
	}
	a.resumedWithToolResult.Store(true)
	content := seam.TextContent("restored final marker")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: request.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: request.Command.MessageID, Terminal: true}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, nil
}

func workingContainsToolResult(sequence *seam.WorkingTurnSequence, callID string) bool {
	if sequence == nil {
		return false
	}
	for _, turn := range sequence.Turns {
		for _, block := range turn.Content.Blocks {
			if block.Type == seam.ContentBlockToolResult && block.ToolResult != nil && block.ToolResult.ToolCallID == seam.OpaqueID(callID) &&
				messageContentText(block.ToolResult.Content) == "retained restore tool result" {
				return true
			}
		}
	}
	return false
}

func containsText(content seam.Content, want string) bool {
	return strings.Contains(messageContentText(content), want)
}
