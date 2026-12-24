package message

import (
	"context"
	"errors"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/toolload"
	"github.com/jeffpierce/gormlin/internal/tools"
	"strings"
	"testing"
	"time"
)

func TestAutomaticPressureRequestsControlledHandoff(t *testing.T) {
	used, window := int64(219000), int64(272000)
	now := time.Now().UTC()
	a := pressureAuthority(seam.ContextWindowMeasurement{Status: "observed", Reason: "last_provider_request", ConversationID: "chat", ModelID: "fixture-model", SelectedBindingID: "binding", MeasurementSource: seam.ContextMeasurementRouteInventory, AttemptID: "prior", InputTokens: &used, WindowTokens: &window, ObservedAt: &now})
	a.store = &keyframeContextStore{}
	a.toolRegistry = tools.NewRegistry()
	a.requestContextRollover = func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
		return seam.ContextRollover{}, nil
	}
	a.finishContextRollover = func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error) { return nil, nil }
	job := &dispatchJob{op: &opState{operationID: "op", generalSettings: seam.GeneralSettings{ContextCompaction: seam.DefaultContextCompactionSettings()}}, hostDefinitions: []seam.ToolDefinition{{Name: "introspect", Description: "compact_controlled"}}}
	job.toolLoad = toolload.New(job.hostDefinitions)
	job.cmd.ConversationID = "chat"
	job.cmd.Input = seam.TextContent("still unanswered")
	job.cmd.Origin = &seam.AcceptedOrigin{Kind: seam.WriterKindLocalGUI}
	req := seam.DispatchRequest{Command: job.cmd, Binding: seam.BindingCoordinate{ExecutionMode: seam.ExecutionModeOrdinary, ModelBindingID: "binding", VendorModelID: "fixture-model"}}
	ctx := context.Background()
	prepared, err := a.prepareProviderContext(ctx, job, nil, req)
	if err != nil || job.handoff != handoffRequested || !admitted(job.advertisedDefinitions(), "introspect") {
		t.Fatalf("pressure: phase %v, err %v", job.handoff, err)
	}
	adapter := &fakeAdapter{behavior: func(_ context.Context, r seam.DispatchRequest, _ seam.StreamSink) (seam.DispatchOutcome, error) {
		if r.Purpose != "" || len(r.HostPromptAppends) == 0 || !strings.Contains(r.HostPromptAppends[len(r.HostPromptAppends)-1].Text, "compact_controlled") || r.Command.Input.Blocks[0].Text != "still unanswered" {
			t.Fatal("lost ordinary prompt or handoff instruction")
		}
		return seam.DispatchOutcome{StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{{Name: "exec"}}}, nil
	}}
	result, err := a.dispatchObservedModel(ctx, job, adapter, prepared, nil)
	if err != nil || len(result.ToolCalls) != 0 || job.handoff != handoffRejected || len(prepared.HostPromptAppends) != 0 {
		t.Fatalf("unrelated call escaped or prompt mutated: %+v %v", result, err)
	}
	if a.requestAutoHandoff(ctx, job, req, window) {
		t.Fatal("second handoff instead of summary recovery")
	}
}

func TestAutomaticHandoffRequiresOnlyControlledCall(t *testing.T) {
	call := seam.ToolCall{Name: "introspect", Arguments: []byte(`{"action":"compact_controlled"}`)}
	out := seam.DispatchOutcome{StopReason: seam.StopReasonToolUse, ToolCalls: []seam.ToolCall{call}}
	if !isHandoffCall(out) {
		t.Fatal("controlled handoff refused")
	}
	out.ToolCalls = append(out.ToolCalls, call)
	if isHandoffCall(out) {
		t.Fatal("batch admitted")
	}
}

func TestHandoffPreservesActiveInputOrUsesSummary(t *testing.T) {
	job := &dispatchJob{working: &seam.WorkingTurnSequence{Turns: []seam.WorkingTurn{{Sequence: 1, Role: seam.WorkingTurnUser, ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: "late"}}, Content: seam.TextContent("correction")}}}}
	job.cmd.Input = seam.TextContent("question")
	if text, ok := handoffInput(job); !ok || text != "question\ncorrection" {
		t.Fatalf("lost input: %q", text)
	}
	job.cmd.Input = seam.TextContent(strings.Repeat("x", seam.MaxHandoffInputBytes))
	if _, ok := handoffInput(job); ok {
		t.Fatal("oversize text accepted")
	}
	job.cmd.Input = seam.Content{Blocks: []seam.ContentBlock{{Type: seam.ContentBlockImage}}}
	if _, ok := handoffInput(job); ok {
		t.Fatal("image would be lost")
	}
}

func TestHandoffNativeDeferralAndStop(t *testing.T) {
	defs := []seam.ToolDefinition{{Name: "introspect"}, {Name: "browser"}}
	host := &seam.HostToolControl{Definitions: defs, Deferral: toolload.New(defs).Deferral()}
	req := seam.DispatchRequest{HostTools: host}
	appendAutoHandoff(&req)
	_, deferred := req.HostTools.Advertised(true)
	if deferred["introspect"] || !deferred["browser"] || !host.Deferral.Deferred["introspect"] {
		t.Fatal("wrong native visibility or mutated ordinary catalog")
	}
	if recoverHandoff(req.Binding, seam.DispatchOutcome{}, context.Canceled) {
		t.Fatal("Stop starts another request")
	}
}

func TestAutomaticHandoffFailureResumesOriginalRound(t *testing.T) {
	for _, mode := range []string{"prose", "cap", "accepted-cap"} {
		t.Run(mode, func(t *testing.T) {
			r := childRedispatchRig(t)
			store := &childOverflowStore{childBoundaryInbox: &childBoundaryInbox{goalAdmissionStore: r.store}}
			r.a.store = store
			r.a.toolRegistry = tools.NewRegistry()
			r.a.requestContextRollover = func(context.Context, seam.ContextRolloverStart) (seam.ContextRollover, error) {
				t.Fatal("bad reply requested rollover")
				return seam.ContextRollover{}, nil
			}
			r.a.finishContextRollover = func(context.Context, seam.OpaqueID) ([]seam.ContextRollover, error) { return nil, nil }
			calls := 0
			adapter := &fakeAdapter{behavior: func(ctx context.Context, req seam.DispatchRequest, sink seam.StreamSink) (seam.DispatchOutcome, error) {
				calls++
				out, err := r.provide(ctx, req, sink)
				if err != nil {
					return out, err
				}
				switch calls {
				case 1:
					if req.Purpose != "" || len(req.HostPromptAppends) == 0 {
						t.Fatal("not a handoff")
					}
					if mode == "accepted-cap" {
						seam.ObserveProviderHandoff(ctx, req.UsageObserver)
					}
					if mode != "prose" {
						return seam.DispatchOutcome{}, errors.New("output capped")
					}
					out.StopReason = seam.StopReasonEndTurn
				case 2:
					if req.Purpose != seam.PurposeContextCompaction {
						t.Fatal("not summary recovery")
					}
					text := seam.TextContent("REQUESTS: continue the task.")
					err = sink.Emit(seam.StreamEvent{EventType: seam.StreamContentDelta, Delta: &text})
					out.StopReason = seam.StopReasonEndTurn
				case 3:
					if req.ContextCheckpointFact == nil || req.Purpose != "" || !strings.Contains(boundaryProviderText(req), "direct input") {
						t.Fatal("lost original round")
					}
					out.StopReason = seam.StopReasonEndTurn
				default:
					t.Fatal("unbounded retry")
				}
				return out, err
			}}
			job, req, _ := claimChildRedispatch(t, r, adapter)
			job.hostDefinitions = []seam.ToolDefinition{{Name: "introspect", Description: "compact_controlled"}}
			req.RouteModel = &r.choice
			req.History.Conversation = seam.Conversation{ConversationID: req.Command.ConversationID, HeadID: req.Command.ConversationHeadID, Generation: req.Command.ExpectedConversationGeneration}
			req.History.Entries = []seam.TranscriptEntry{{MessageID: "earlier", ConversationGeneration: 1, Input: seam.TextContent(strings.Repeat("Earlier operator request. ", 75))}}
			used, window := int64(250000), int64(272000)
			now := time.Now().UTC()
			r.a.readContextWindow = pressureAuthority(seam.ContextWindowMeasurement{Status: "observed", Reason: "last_provider_request", ConversationID: job.cmd.ConversationID, ModelID: req.Binding.VendorModelID, MeasurementSource: seam.ContextMeasurementRouteInventory, AttemptID: "prior", InputTokens: &used, WindowTokens: &window, ObservedAt: &now}).readContextWindow
			sink := newSequencedSink(&fakeSink{}, job.op.configRevision, job.op, job.cmd, "fixture")
			_, _, err := r.a.dispatchProviderRounds(r.ctx, job, adapter, req, sink, job.working, true)
			if err != nil || calls != 3 || store.saves != 1 {
				t.Fatalf("calls=%d saves=%d err=%v", calls, store.saves, err)
			}
		})
	}
}

func TestHandoffDoesNotProtectAnAnsweredCorrection(t *testing.T) {
	req := seam.DispatchRequest{WorkingTurns: &seam.WorkingTurnSequence{Revision: 2, Turns: []seam.WorkingTurn{
		{Sequence: 1, Role: seam.WorkingTurnUser, Content: seam.TextContent("old correction"), ControlLinks: []seam.WorkingTurnControlLink{{InboxItemID: "old", InboxDeliveryState: seam.InboxStateDelivered}}},
		{Sequence: 2, Role: seam.WorkingTurnAssistant, Content: seam.TextContent("answer")},
	}}}
	selected, err := prepareContextSourcePlan(beforeHandoffBoundary(req, 0), nil, 0, true)
	if err != nil || selected.plan.CoveredWorkingSequence != 2 {
		t.Fatalf("answered input blocked summary: covered=%d err=%v", selected.plan.CoveredWorkingSequence, err)
	}
}
