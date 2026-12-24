package message

import (
	"context"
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
