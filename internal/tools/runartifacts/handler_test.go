package runartifacts

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

type publisherCapture struct {
	caller seam.RunArtifactCaller
	calls  int
}

func (p *publisherCapture) PublishRunArtifacts(_ context.Context, caller seam.RunArtifactCaller, _ seam.RunArtifactPublishCommand) (seam.RunArtifactPublication, error) {
	p.caller = caller
	p.calls++
	return seam.RunArtifactPublication{RunID: caller.RunID}, nil
}

func TestHandlerForwardsAcceptedWorkEndpoint(t *testing.T) {
	endpoint := seam.SurfaceEndpoint{EndpointID: "endpoint-42", PrincipalID: "principal-9", HostID: "host-3"}
	accepted := &seam.AcceptedOrigin{
		AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint},
		Kind:                 "work",
		Work:                 &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{PrincipalID: endpoint.PrincipalID}},
	}
	publisher := &publisherCapture{}
	execution := tools.ExecutionContext{
		OperationID: "operation-5", ToolCallID: "call-8", AcceptedOrigin: accepted,
		StandingAgentID: "agent-2", ConfigRevision: seam.ConfigRevisionString("revision-6"),
	}
	ctx := workspace.WithRoot(tools.WithExecutionContext(context.Background(), execution), workspace.Root{Path: t.TempDir(), Source: workspace.SourceOverride})
	_, err := Handler(publisher)(ctx, tools.ToolCall{ID: "call-8", Arguments: json.RawMessage(`{"action":"publish","run_id":"run-4","intent":"retain output","files":[{"path":"result.txt","location_intent":"workspace"}]}`)})
	if err != nil {
		t.Fatalf("handler error: %v", err)
	}
	if got := publisher.caller.Endpoint; got != endpoint {
		t.Fatalf("publisher endpoint = %+v, want accepted endpoint %+v", got, endpoint)
	}
	if publisher.caller.RunID != "run-4" || publisher.caller.PrincipalID != endpoint.PrincipalID ||
		publisher.caller.OperationID != execution.OperationID || publisher.caller.ToolCallID != execution.ToolCallID ||
		publisher.caller.StandingAgentID != execution.StandingAgentID || publisher.caller.ConfigRevision.String() != execution.ConfigRevision.String() {
		t.Fatalf("publisher caller identity = %+v, want accepted execution identity", publisher.caller)
	}
	if publisher.caller.Workspace == nil || publisher.caller.Workspace.Selection.Path != ctxRoot(t, ctx) ||
		publisher.caller.Workspace.Selection.Source != workspace.SourceOverride {
		t.Fatalf("publisher workspace = %+v, want pinned workspace", publisher.caller.Workspace)
	}
}

func ctxRoot(t *testing.T, ctx context.Context) string {
	t.Helper()
	root, ok := workspace.PinnedRoot(ctx)
	if !ok {
		t.Fatal("test context lost pinned workspace")
	}
	return root.Path
}
