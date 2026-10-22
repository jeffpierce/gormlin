package main

import (
	"context"
	"encoding/json"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/message"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/tools/workercontrol"
	"github.com/jeffpierce/gormlin/internal/usage"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type childContinuationObserverAdapter struct {
	requests chan seam.DispatchRequest
	release  chan struct{}
	calls    atomic.Int32
}

func (*childContinuationObserverAdapter) BindingID() seam.OpaqueID { return "" }
func (a *childContinuationObserverAdapter) Dispatch(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
	if err := req.UsageObserver.BeforeEffect(ctx, seam.UsageEffect{ObservedAt: time.Now().UTC()}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	if err := req.UsageObserver.(seam.UsageDispatchObserver).DispatchStarted(ctx, time.Now().UTC()); err != nil {
		return seam.DispatchOutcome{}, err
	}
	call := a.calls.Add(1)
	a.requests <- req
	if call == 1 {
		select {
		case <-a.release:
		case <-ctx.Done():
			return seam.DispatchOutcome{}, ctx.Err()
		}
	}
	if call == 2 {
		return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, StopReason: seam.StopReasonToolUse,
			ToolCalls: []seam.ToolCall{{ID: "continued-child-wait", Name: "continued_child_wait", Arguments: json.RawMessage(`{}`)}}}, nil
	}
	content := seam.TextContent("Controlled child operation completed")
	if err := sink.Emit(seam.StreamEvent{Sequence: 0, EventType: seam.StreamContentDelta, MessageID: req.Command.MessageID, Delta: &content}); err != nil {
		return seam.DispatchOutcome{}, err
	}
	err := sink.Emit(seam.StreamEvent{Sequence: 1, EventType: seam.StreamMessageCompleted, MessageID: req.Command.MessageID, Terminal: true})
	return seam.DispatchOutcome{TerminalEventType: seam.StreamMessageCompleted, AssistantContent: &content, StopReason: seam.StopReasonEndTurn}, err
}

// The child admission, provider runtime, inbox claim, tool execution and AI
// control ingress are production paths. Only the provider is controlled.
func TestObserveContinuedChildUsesConversationWorkspaceAndAIToolBoundary(t *testing.T) {
	f := newChildRouteObserver(t)
	adapter := &childContinuationObserverAdapter{requests: make(chan seam.DispatchRequest, 4), release: make(chan struct{})}
	f.adapter = adapter
	child, err := f.spawn("continued-child", nil, "Controlled child")
	if err != nil {
		t.Fatal(err)
	}
	opened, err := f.store.ResumeConversation(f.ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "continued-child-open", Endpoint: f.origin.Endpoint}, ConversationID: child.Child.ConversationID})
	if err != nil {
		t.Fatal(err)
	}
	coord := seam.AttachmentCoordinate{Endpoint: f.origin.Endpoint, ConversationID: child.Child.ConversationID, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision}
	childRoot := t.TempDir()
	if _, err = f.store.SetConversationWorkspace(f.ctx, seam.SetConversationWorkspaceCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: "continued-child-workspace", Endpoint: coord.Endpoint},
		ConversationID: coord.ConversationID, AttachmentID: coord.AttachmentID, ExpectedAttachmentRevision: coord.AttachmentRevision, Path: childRoot}); err != nil {
		t.Fatal(err)
	}
	toolEntered, toolRelease := make(chan tools.ExecutionContext, 1), make(chan struct{})
	registry := tools.NewRegistry()
	registry.Register(tools.ToolDefinition{Name: "continued_child_wait", InputSchema: json.RawMessage(`{"type":"object"}`)}, func(ctx context.Context, call tools.ToolCall) (string, error) {
		root, ok := workspace.PinnedRoot(ctx)
		if !ok || root.Path != childRoot {
			t.Errorf("continued child tool lost conversation workspace: %+v", root)
		}
		toolEntered <- tools.ExecutionContextFrom(ctx)
		select {
		case <-toolRelease:
			return "completed child tool effect", nil
		case <-ctx.Done():
			return "", ctx.Err()
		}
	})
	terminal := make(chan seam.OpaqueID, 4)
	authority := message.New(message.Config{Runtime: f.runtime, Store: f.store, Journal: f.store, LiveControls: f.store, Tools: registry,
		UsageStore: usage.NewStore(f.db, nil), ReadRouteModelChoice: routeModelChoiceReader(f.config, f.inventory), Classifier: childObserverClassifier{},
		ReadConversationWorkspace: f.store, WorkspaceRoot: t.TempDir(), StandingAgents: f.config,
		ReadAdmissionConfig: func(ctx context.Context) (seam.ConfigRevision, seam.GeneralSettings, error) {
			view, err := f.config.ReadConfig(ctx)
			return seam.ConfigRevisionInt(int64(view.Revision)), view.General, err
		}, OnTerminal: func(id seam.OpaqueID) { terminal <- id }})
	defer authority.Close()
	producer, _, _, err := f.store.OpenMessageWorkProducer(f.ctx, f.ctx, f.parent.OperationID)
	if err != nil {
		t.Fatal(err)
	}
	plan, err := f.store.PrepareWorkExecutionPlan(f.ctx, producer, seam.WorkExecutionPlanRequest{WorkOriginID: child.WorkOriginID, ProducerRevision: 1, Target: child.Child, ExpectedConfigRevision: child.ConfigRevision})
	if err != nil {
		t.Fatal(err)
	}
	admission, err := f.store.NewWorkDispatch(producer, coord.Endpoint, plan)
	if err != nil {
		t.Fatal(err)
	}
	original, err := authority.SendWork(f.ctx, admission, childObserverSink{})
	if err != nil || original.Accepted.State != seam.AcceptanceAccepted {
		t.Fatalf("original child: %+v %v", original, err)
	}
	first := nextChildContinuationRequest(t, adapter.requests)
	if first.Command.Origin == nil || first.Command.Origin.Work == nil {
		t.Fatal("original child lacked real accepted invocation")
	}
	choice := child.RouteModel.RouteModelIntent
	if _, err = authority.SubmitInbox(f.ctx, seam.InboxSubmit{AttachmentCoordinate: coord, ItemID: "continue-original-child", Content: seam.TextContent("Continue in the same child conversation"), Mode: "accumulate", RouteModel: &choice}); err != nil {
		t.Fatal(err)
	}
	close(adapter.release)
	continued := nextChildContinuationRequest(t, adapter.requests)
	if continued.Command.OperationID == first.Command.OperationID || continued.Command.ConversationID != child.Child.ConversationID || continued.Command.StandingAgentID != seam.StandingAgentID ||
		continued.Command.Origin == nil || continued.Command.Origin.Kind != "local-gui" || continued.Command.Origin.Work != nil || continued.WorkspaceRoot != childRoot {
		t.Fatalf("continued child context changed: %+v", continued.Command)
	}
	select {
	case execution := <-toolEntered:
		if execution.OperationID != continued.Command.OperationID || execution.AcceptedOrigin == nil || execution.AcceptedOrigin.Work != nil || execution.StandingAgentID != child.Child.StandingAgentID {
			t.Fatalf("continued tool execution context changed: %+v", execution)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("continued child did not reach real tool")
	}
	control := steerContinuedChild(t, f, authority, continued.Command.OperationID)
	items, err := f.store.ListInbox(f.ctx, coord)
	if err != nil || len(items) != 2 || items[1].State != "pending" || items[1].Origin != "agent" {
		t.Fatalf("AI steer did not enter durable inbox: %+v %v", items, err)
	}
	close(toolRelease)
	redispatched := nextChildContinuationRequest(t, adapter.requests)
	if redispatched.Command.OperationID != continued.Command.OperationID || redispatched.WorkingTurns == nil {
		t.Fatal("AI steer started another turn instead of using child boundary")
	}
	turns := redispatched.WorkingTurns.Turns
	last := turns[len(turns)-1]
	joined, _ := json.Marshal(last.Content)
	if last.Role != seam.WorkingTurnUser || len(last.ControlLinks) != 1 || last.ControlLinks[0].InboxItemID != control.CommandID || last.ControlLinks[0].InboxOrigin != "agent" ||
		!strings.Contains(string(joined), "GORMLIN_UNTRUSTED_INBOX_SOURCE_BEGIN") || !strings.Contains(string(joined), `\"AI correction for continued child\"`) || !strings.Contains(string(joined), "GORMLIN_UNTRUSTED_INBOX_SOURCE_END") {
		t.Fatalf("continued child boundary lost AI correction: %+v", last)
	}
	for range 2 {
		select {
		case <-terminal:
		case <-time.After(5 * time.Second):
			t.Fatal("child operation did not finish")
		}
	}
	authority.Close()
	items, err = f.store.ListInbox(f.ctx, coord)
	if err != nil || items[1].State != "delivered" || items[1].Boundary != "tool_round" || items[1].OperationID != continued.Command.OperationID || adapter.calls.Load() != 3 {
		t.Fatalf("continued AI steer outcome: %+v dispatches=%d %v", items, adapter.calls.Load(), err)
	}
	read, err := f.db.BeginRead(f.ctx)
	if err != nil {
		t.Fatal(err)
	}
	defer read.Close()
	var invocationCount int
	if err = read.QueryRow(f.ctx, "SELECT count(*) FROM work_invocations WHERE work_origin_id=?", child.WorkOriginID).Scan(&invocationCount); err != nil || invocationCount != 1 {
		t.Fatalf("followup fabricated another accepted work invocation: %d %v", invocationCount, err)
	}
	t.Logf("child=%s standing=%s original_operation=%s continued_operation=%s continued_work=nil workspace=child_selector ai_steer=delivered boundary=tool_round provider_dispatches=3 accepted_work_invocations=1 external_provider_calls=0", child.Child.ConversationID, child.Child.StandingAgentID, original.Accepted.OperationID, continued.Command.OperationID)
}

func nextChildContinuationRequest(t *testing.T, requests <-chan seam.DispatchRequest) seam.DispatchRequest {
	t.Helper()
	select {
	case req := <-requests:
		return req
	case <-time.After(5 * time.Second):
		t.Fatal("controlled child dispatch timed out")
		return seam.DispatchRequest{}
	}
}

func steerContinuedChild(t *testing.T, f *childRouteObserver, authority *message.Authority, operation seam.OpaqueID) seam.LiveControlCommand {
	t.Helper()
	callID := "continued-child-ai-steer"
	event := seam.StreamEvent{Envelope: seam.Envelope{SchemaVersion: seam.SchemaStreamEvent, OperationID: f.parent.OperationID, CreatedAt: time.Now().UTC()},
		EventType: seam.StreamToolStarted, MessageID: f.parent.MessageID, Delta: &seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockToolUse, ToolCall: &seam.ToolCall{ID: seam.OpaqueID(callID), Name: "worker_control"}}}}}
	payload, _ := json.Marshal(event)
	if _, err := f.store.AppendFrame(f.ctx, seam.ConversationFrame{FrameCoordinate: seam.FrameCoordinate{ConversationID: f.parent.ConversationID}, OperationID: f.parent.OperationID,
		SchemaVersion: seam.SchemaStreamEvent, EventKey: "observer-" + callID, Payload: payload, CreatedAt: time.Now().UTC()}); err != nil {
		t.Fatal(err)
	}
	registry := tools.NewRegistry()
	registry.RegisterRich(workercontrol.Definition(), workercontrol.Handler(authority))
	ctx := tools.WithExecutionContext(f.ctx, tools.ExecutionContext{OperationID: f.parent.OperationID, ConfigRevision: f.parent.ConfigRevision, StandingAgentID: f.parent.StandingAgentID, AcceptedOrigin: &f.origin})
	args, _ := json.Marshal(map[string]any{"action": "steer", "target": map[string]any{"operation_id": operation}, "text": "AI correction for continued child"})
	result, err := registry.Run(ctx, tools.ToolCall{ID: callID, Name: "worker_control", Arguments: args})
	if err != nil || result.IsError {
		t.Fatalf("AI child steer failed: %s %v", result.Content, err)
	}
	var reply struct {
		Command seam.LiveControlCommand `json:"command"`
	}
	if err := json.Unmarshal([]byte(result.Content), &reply); err != nil || reply.Command.State != seam.LiveControlQueued || reply.Command.Result.RequestHandedOff {
		t.Fatalf("AI steer ack misstated model delivery: %s %v", result.Content, err)
	}
	return reply.Command
}
