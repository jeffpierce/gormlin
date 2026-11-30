package dag

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/config"
	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type noteFamilyCaller struct{}

func (noteFamilyCaller) ReadAcceptedToolCaller(context.Context, seam.LiveControlActor) (seam.Accepted, error) {
	return seam.Accepted{ConversationID: "parent", StandingAgentID: "prime"}, nil
}

func (noteFamilyCaller) ValidateDAGReplayActor(context.Context, seam.LiveControlActor, seam.SurfaceEndpoint) error {
	return nil
}

type noteFamilyControl struct{ command seam.DAGTaskCommand }

func (*noteFamilyControl) QueryDAG(context.Context, seam.DAGQuery) (seam.DAGSnapshot, error) {
	return seam.DAGSnapshot{}, nil
}

func (*noteFamilyControl) CreateDAG(context.Context, seam.DAGCreateCommand) (seam.DAGMutation, error) {
	return seam.DAGMutation{}, nil
}

func (p *noteFamilyControl) ControlDAG(_ context.Context, command seam.DAGTaskCommand) (seam.DAGMutation, error) {
	p.command = command
	return seam.DAGMutation{SchemaVersion: seam.DAGMutationSchema, CommandID: command.CommandID, Disposition: "noted"}, nil
}

func TestTaskNoteToolFamilyDispatchesQualifiedControl(t *testing.T) {
	endpoint := seam.SurfaceEndpoint{PrincipalID: "principal"}
	origin := &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: "parent"}, Kind: seam.WriterKindLocalGUI}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "prime-operation", ToolCallID: "call-note",
		AcceptedOrigin: origin, StandingAgentID: "prime", ConfigRevision: seam.ConfigRevisionInt(1)})
	control := &noteFamilyControl{}
	handler := Handler(Config{Lifetime: context.Background(), Store: noteFamilyCaller{}, Control: control, Endpoint: endpoint,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil }})
	call := tools.ToolCall{ID: "call-note", Name: "dag", Arguments: json.RawMessage(`{"action":"task_note","run_id":"run-1","task_id":"task-1","text":"cover the empty input"}`)}
	if _, err := handler(ctx, call); err != nil {
		t.Fatal(err)
	}
	got := control.command
	if got.Action != seam.DAGActionTaskNote || got.RunID != "run-1" || got.TaskID != "task-1" || got.Reason != "cover the empty input" ||
		got.Endpoint != endpoint || got.CommandID == "" || !got.FromAgent || got.Actor == nil || got.Actor.OperationID != "prime-operation" || got.Actor.ToolCallID != "call-note" {
		t.Fatalf("task_note family command = %+v", got)
	}
}

func TestReview398RetryTextToolFamilyDispatches(t *testing.T) {
	endpoint := seam.SurfaceEndpoint{PrincipalID: "principal"}
	origin := &seam.AcceptedOrigin{AttachmentCoordinate: seam.AttachmentCoordinate{Endpoint: endpoint, ConversationID: "parent"}, Kind: seam.WriterKindLocalGUI}
	ctx := tools.WithExecutionContext(context.Background(), tools.ExecutionContext{OperationID: "prime-operation", ToolCallID: "call-retry",
		AcceptedOrigin: origin, StandingAgentID: "prime", ConfigRevision: seam.ConfigRevisionInt(1)})
	control := &noteFamilyControl{}
	handler := Handler(Config{Lifetime: context.Background(), Store: noteFamilyCaller{}, Control: control, Endpoint: endpoint,
		ReadConfig: func(context.Context) (config.Snapshot, error) { return config.Snapshot{}, nil }})
	call := tools.ToolCall{ID: "call-retry", Name: "dag", Arguments: json.RawMessage(`{"action":"retry","run_id":"run-1","task_id":"task-1","text":"continue from the boundary test"}`)}
	if _, err := handler(ctx, call); err != nil {
		t.Fatal(err)
	}
	if got := control.command; got.Action != seam.DAGActionRetry || got.RunID != "run-1" || got.TaskID != "task-1" || got.Reason != "continue from the boundary test" {
		t.Fatalf("retry text tool command = %+v", got)
	}
}
