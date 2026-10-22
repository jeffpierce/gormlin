package main

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/policypark"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

func TestPolicyMessagePartialEffectSurvivesLaterBoundaryCancel(t *testing.T) {
	f := newChildRouteObserver(t)
	endpoint := f.origin.Endpoint
	f.store.SetCurrentEndpoint(endpoint)
	f.store.EnablePolicyParks()
	applyObserverOneRequestLimit(t, f)

	var toolCalls atomic.Int32
	f.registry.Register(tools.ToolDefinition{Name: "partial_boundary_tool", InputSchema: json.RawMessage(`{"type":"object"}`)},
		func(context.Context, tools.ToolCall) (string, error) {
			toolCalls.Add(1)
			return "controlled tool completed", nil
		})
	adapter := &partialBoundaryAdapter{}
	f.adapter = adapter
	f.activate()
	choice, _, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(2), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	call := newPolicyMessageInvocation(t, f, choice)
	originalInput := messageContentText(call.command.Input)
	authority := newPartialBoundaryAuthority(f, call)
	defer authority.Close()
	accepted, err := authority.Send(f.ctx, call.command, call.sink)
	if err != nil || accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("message admission: accepted=%+v error=%v", accepted, err)
	}
	park := awaitPartialBoundaryPark(t, f, endpoint.PrincipalID, accepted.OperationID, call, adapter, &toolCalls)
	if park.State != "parked" || adapter.calls.Load() != 1 || adapter.dispatchMarkers.Load() != 1 || adapter.effectMarkers.Load() != 1 || toolCalls.Load() != 1 {
		t.Fatalf("second provider boundary did not park after one real round and tool: park=%+v adapter=%d dispatch=%d effect=%d tools=%d",
			park, adapter.calls.Load(), adapter.dispatchMarkers.Load(), adapter.effectMarkers.Load(), toolCalls.Load())
	}
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 0 || call.sink.errors.Load() != 0 {
		t.Fatalf("parked operation already terminalized: accepted=%d results=%d errors=%d",
			call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load())
	}
	denied := readObserverUsageView(t, f.db, park.AttemptID)
	if denied.Outcome != string(seam.OutcomeHeld) || !denied.NoEffectQualified || denied.EffectAt != nil || denied.DispatchedAt != nil || denied.FinishedAt == nil ||
		denied.PolicyDecision == nil || denied.PolicyDecision.Outcome != "held" {
		t.Fatalf("later count boundary lacks retained no-effect hold: outcome=%s no_effect=%t effect=%v dispatched=%v policy=%+v",
			denied.Outcome, denied.NoEffectQualified, denied.EffectAt, denied.DispatchedAt, denied.PolicyDecision)
	}

	rulings, err := policypark.NewController(f.store, f.config, endpoint.PrincipalID, slog.Default())
	if err != nil {
		t.Fatal(err)
	}
	host := &policyParkHost{ctx: f.ctx, messages: authority, rulings: rulings, principal: endpoint.PrincipalID, log: slog.Default()}
	_, err = host.RulePolicyPark(f.ctx, seam.PolicyParkRulingCommand{CatalogActionOwner: seam.CatalogActionOwner{
		CommandID: "observer-partial-boundary-cancel", Endpoint: endpoint}, ParkID: park.ParkID,
		Action: seam.PolicyParkCancel, ObservedConfigRevision: 2})
	if err != nil {
		t.Fatalf("actual cancel controller path: %v", err)
	}
	select {
	case <-call.terminal:
	case <-time.After(8 * time.Second):
		_, _ = authority.Cancel(context.Background(), accepted.OperationID)
		t.Fatal("original operation did not terminalize after cancel")
	}
	result := awaitPolicyMessageResult(t, call.sink)
	if result.OperationID != accepted.OperationID || result.Outcome != seam.OutcomeCancelled || result.Error == nil ||
		result.Error.Code != seam.CodeCancelled || !result.PartialCommitted || result.Response == nil {
		t.Fatalf("cancel result lost original partial operation: operation=%s outcome=%s error=%+v partial=%t response_present=%t",
			result.OperationID, result.Outcome, result.Error, result.PartialCommitted, result.Response != nil)
	}
	if call.sink.accepted.Load() != 1 || call.sink.results.Load() != 1 || call.sink.errors.Load() != 1 ||
		adapter.calls.Load() != 1 || adapter.dispatchMarkers.Load() != 1 || adapter.effectMarkers.Load() != 1 || toolCalls.Load() != 1 {
		t.Fatalf("cancel duplicated acceptance/effect or tool: accepted=%d results=%d errors=%d adapter=%d dispatch=%d effect=%d tools=%d",
			call.sink.accepted.Load(), call.sink.results.Load(), call.sink.errors.Load(), adapter.calls.Load(), adapter.dispatchMarkers.Load(), adapter.effectMarkers.Load(), toolCalls.Load())
	}
	acceptedEvent := <-call.sink.acceptedEvents
	if acceptedEvent.OperationID != accepted.OperationID || acceptedEvent.MessageID != call.command.MessageID ||
		acceptedEvent.Input == nil || messageContentText(*acceptedEvent.Input) != originalInput {
		t.Fatalf("original human acceptance changed: operation=%s message=%s input_present=%t", acceptedEvent.OperationID, acceptedEvent.MessageID, acceptedEvent.Input != nil)
	}
	transcript, err := f.store.LoadTranscript(f.ctx, call.command.ConversationID)
	if err != nil || transcript.Conversation.Generation != call.command.ExpectedConversationGeneration+1 || len(transcript.Entries) != 1 {
		t.Fatalf("partial cancellation did not advance one original transcript entry: generation=%d entries=%d error=%v",
			transcript.Conversation.Generation, len(transcript.Entries), err)
	}
	entry := transcript.Entries[0]
	if entry.OperationID != accepted.OperationID || entry.Outcome != seam.OutcomeCancelled || !entry.PartialCommitted ||
		messageContentText(entry.Input) != originalInput || entry.Response == nil {
		t.Fatalf("committed transcript lost original cancellation pair: op=%s outcome=%s partial=%t input=%q response_present=%t",
			entry.OperationID, entry.Outcome, entry.PartialCommitted, messageContentText(entry.Input), entry.Response != nil)
	}
	assertPartialToolBlocks(t, *entry.Response)
	page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: endpoint.PrincipalID, OperationID: accepted.OperationID})
	if err != nil || len(page.Items) != 0 {
		t.Fatalf("cancelled park remains active: parks=%+v error=%v", page.Items, err)
	}
	t.Logf("operation=%s cancelled=true partial_committed=true transcript_generation=%d input_once=true tool_calls=%d provider_dispatches=%d paid_provider_calls=1 later_boundary_held_no_effect=true",
		accepted.OperationID, transcript.Conversation.Generation, toolCalls.Load(), adapter.calls.Load())
}

func awaitPartialBoundaryPark(t *testing.T, f *childRouteObserver, principal, operation seam.OpaqueID, call policyMessageInvocation,
	adapter *partialBoundaryAdapter, toolsRan *atomic.Int32) seam.PolicyParkView {
	t.Helper()
	deadline := time.NewTimer(6 * time.Second)
	defer deadline.Stop()
	ticker := time.NewTicker(40 * time.Millisecond)
	defer ticker.Stop()
	for {
		page, err := f.store.ReadPolicyParks(f.ctx, seam.PolicyParkQuery{PrincipalID: principal, OperationID: operation})
		if err != nil {
			t.Fatal(err)
		}
		if len(page.Items) == 1 {
			return page.Items[0]
		}
		select {
		case <-call.terminal:
			select {
			case result := <-call.sink.result:
				if result.Error == nil {
					t.Fatalf("message terminalized before later-boundary park: outcome=%s partial=%t", result.Outcome, result.PartialCommitted)
				}
				cause := result.Error.UnderlyingCause
				t.Fatalf("message terminalized before later-boundary park: outcome=%s code=%s phase=%s cause_source=%s cause_type=%s cause_message=%q error_message=%q partial=%t adapter_dispatches=%d adapter_error=%q tool_calls=%d",
					result.Outcome, result.Error.Code, result.Error.Phase, cause.Source, cause.Type, cause.Message, result.Error.Message,
					result.PartialCommitted, adapter.calls.Load(), adapter.lastError, toolsRan.Load())
			case <-time.After(time.Second):
				t.Fatal("message terminal callback preceded its result")
			}
		case <-deadline.C:
			t.Fatalf("actual message authority did not retain a policy park for operation %s", operation)
		case <-ticker.C:
		}
	}
}

func applyObserverOneRequestLimit(t *testing.T, f *childRouteObserver) {
	t.Helper()
	_, metadata, failure := routeModelChoiceReader(f.config, f.inventory)(f.ctx, seam.ConfigRevisionInt(1), f.selection())
	if failure != nil {
		t.Fatal(failure)
	}
	now := time.Now().UTC()
	rule := seam.RequestLimitRule{PolicyID: "observer-partial-one-request", Scope: seam.RequestLimitScope{
		AccountID: "observer-account", RouteInstanceID: "observer-route", VendorModelID: "future-model",
		ExecutionMode: seam.ExecutionModeOrdinary, BillingLaneID: "observer-payer", IntendedClass: metadata.IntendedClass},
		Enabled: true, RequestLimit: 1, WindowStart: now.Add(-time.Minute), WindowEnd: now.Add(time.Hour)}
	receipt, err := f.config.ApplyConfig(f.ctx, seam.ConfigApplyCommand{CommandID: "observer-partial-count-rule",
		ExpectedRevision: 1, Source: "test", Patch: seam.ConfigPatch{RequestLimit: &rule}})
	if err != nil || receipt.Outcome != "applied" || receipt.ResultingRevision == nil || *receipt.ResultingRevision != 2 {
		t.Fatalf("apply count rule: receipt=%+v error=%v", receipt, err)
	}
}

func newPartialBoundaryAuthority(f *childRouteObserver, call policyMessageInvocation) *message.Authority {
	return message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store,
		UsageStore: call.usage, PolicyParks: true, Tools: f.registry, ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory),
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, Classifier: childObserverClassifier{}, OnTerminal: func(id seam.OpaqueID) { call.terminal <- id }})
}

func assertPartialToolBlocks(t *testing.T, response seam.Content) {
	t.Helper()
	textSeen, callSeen, resultSeen := false, false, false
	for _, block := range response.Blocks {
		switch block.Type {
		case seam.ContentBlockText:
			textSeen = textSeen || block.Text == "text retained before next boundary"
		case seam.ContentBlockToolUse:
			callSeen = block.ToolCall != nil && block.ToolCall.ID == "partial-boundary-call" && block.ToolCall.Name == "partial_boundary_tool"
		case seam.ContentBlockToolResult:
			resultSeen = block.ToolResult != nil && block.ToolResult.ToolCallID == "partial-boundary-call" && !block.ToolResult.IsError &&
				messageContentText(block.ToolResult.Content) == "controlled tool completed"
		}
	}
	if !textSeen || !callSeen || !resultSeen {
		t.Fatalf("partial response lost earlier provider/tool work: text=%t tool_use=%t tool_result=%t block_count=%d", textSeen, callSeen, resultSeen, len(response.Blocks))
	}
}

type partialBoundaryAdapter struct {
	calls           atomic.Int32
	dispatchMarkers atomic.Int32
	effectMarkers   atomic.Int32
	lastError       string
}

func (*partialBoundaryAdapter) BindingID() seam.OpaqueID { return "" }
func (a *partialBoundaryAdapter) Dispatch(ctx context.Context, request seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if a.calls.Add(1) != 1 {
		a.lastError = "controlled adapter received an unexpected second dispatch"
		return seam.DispatchOutcome{}, fmt.Errorf("%s", a.lastError)
	}
	if err := request.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		a.lastError = err.Error()
		return seam.DispatchOutcome{}, err
	}
	a.effectMarkers.Add(1)
	marker, ok := request.UsageObserver.(seam.UsageDispatchObserver)
	if !ok {
		a.lastError = "usage dispatch marker missing"
		return seam.DispatchOutcome{}, fmt.Errorf("%s", a.lastError)
	}
	if err := marker.DispatchStarted(ctx, time.Now().UTC()); err != nil {
		a.lastError = err.Error()
		return seam.DispatchOutcome{}, err
	}
	a.dispatchMarkers.Add(1)
	content := seam.TextContent("text retained before next boundary")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: request.Command.MessageID, Delta: &content}); err != nil {
		a.lastError = err.Error()
		return seam.DispatchOutcome{}, err
	}
	if err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: request.Command.MessageID, Terminal: true}); err != nil {
		a.lastError = err.Error()
		return seam.DispatchOutcome{}, err
	}
	toolCall := seam.ToolCall{ID: "partial-boundary-call", IDSource: seam.ToolCallIDProvider, Name: "partial_boundary_tool",
		Arguments: json.RawMessage(`{}`), Index: 0}
	assistant := seam.Content{Blocks: []seam.ContentBlock{
		{Type: seam.ContentBlockText, Text: "text retained before next boundary"},
		{Type: seam.ContentBlockToolUse, ToolCall: &toolCall},
	}}
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &assistant,
		StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{toolCall}}, nil
}
