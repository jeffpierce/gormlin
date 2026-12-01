package runartifacts

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
	"github.com/jeffpierce/gormlin/internal/workspace"
)

func TestPublishRouteDefaultsRunFromAcceptedDAGWorker(t *testing.T) {
	var logs bytes.Buffer
	old := slog.Default()
	slog.SetDefault(slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	t.Cleanup(func() { slog.SetDefault(old) })

	endpoint := seam.SurfaceEndpoint{PrincipalID: "principal", HostID: "host"}
	origin := &seam.AcceptedOrigin{Kind: "work", AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint},
		Work: &seam.AcceptedWorkOrigin{Producer: seam.WorkProducerIdentity{
			Kind: seam.DAGRunWorkProducerKind, ResourceID: "host-run", PrincipalID: endpoint.PrincipalID,
		}},
	}
	publisher := &publisherCapture{}
	call := tools.ToolCall{ID: "call", Arguments: json.RawMessage(
		`{"action":"publish","intent":"retain output","files":[{"path":"result.txt","location_intent":"workspace"}]}`,
	)}
	ctx := workspace.WithRoot(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ToolCallID: call.ID, StandingAgentID: "worker",
		ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: origin,
	}), workspace.Root{Path: t.TempDir(), Source: workspace.SourceOverride})
	result, err := Handler(publisher)(ctx, call)
	log := logs.String()
	if err != nil || result.Content == "" || publisher.calls != 1 || publisher.caller.RunID != "host-run" {
		t.Fatalf("worker publish result=%+v caller=%+v calls=%d err=%v", result, publisher.caller, publisher.calls, err)
	}
	if !strings.Contains(log, "run_artifacts inferred run from accepted DAG worker") ||
		!strings.Contains(log, "cause=accepted_dag_worker_origin") || !strings.Contains(log, "receipt=true") {
		t.Fatalf("host-derived run was not logged with a receipt and cause: %s", log)
	}
	var schema struct {
		Required []string `json:"required"`
	}
	if err := json.Unmarshal(Definition().InputSchema, &schema); err != nil {
		t.Fatalf("run_artifacts schema is invalid: %v", err)
	}
	for _, required := range schema.Required {
		if required == "run_id" {
			t.Fatalf("run_artifacts schema still requires run_id: %s", Definition().InputSchema)
		}
	}
	if !strings.Contains(Definition().Description, "DAG workers may omit run_id") ||
		!strings.Contains(Definition().Description, "Other callers provide run_id") {
		t.Fatalf("run_artifacts description does not describe optional worker run_id: %s", Definition().Description)
	}
}

func TestPublishRouteStillShowsRunIDRefusalToCallerWithoutDAGRun(t *testing.T) {
	publisher := &publisherCapture{}
	call := tools.ToolCall{ID: "call", Arguments: json.RawMessage(
		`{"action":"publish","intent":"retain output","files":[{"path":"result.txt","location_intent":"workspace"}]}`,
	)}
	origin := &seam.AcceptedOrigin{Kind: "local-gui", AttachmentCoordinate: seam.AttachmentCoordinate{
		Endpoint: seam.SurfaceEndpoint{PrincipalID: "principal", HostID: "host"},
	}}
	ctx := workspace.WithRoot(tools.WithExecutionContext(context.Background(), tools.ExecutionContext{
		OperationID: "operation", ToolCallID: call.ID, StandingAgentID: "agent",
		ConfigRevision: seam.ConfigRevisionInt(1), AcceptedOrigin: origin,
	}), workspace.Root{Path: t.TempDir(), Source: workspace.SourceOverride})
	_, err := Handler(publisher)(ctx, call)
	if err == nil || !strings.Contains(err.Error(), "run_id is required unless the accepted caller is a DAG worker.") ||
		publisher.calls != 0 {
		t.Fatalf("caller without a DAG run did not receive the run_id refusal: err=%v calls=%d", err, publisher.calls)
	}
}
