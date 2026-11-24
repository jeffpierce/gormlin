package standingagent

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

type lifecycleProbe struct {
	mutations int
	reads     int
}

func (p *lifecycleProbe) RetireStandingAgent(context.Context, seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	p.mutations++
	return seam.StandingAgentRetirement{}, nil
}

func (p *lifecycleProbe) RestoreStandingAgent(context.Context, seam.OpaqueID) (seam.StandingAgentRetirement, error) {
	p.mutations++
	return seam.StandingAgentRetirement{}, nil
}

func (p *lifecycleProbe) ListRetiredStandingAgents(context.Context) ([]seam.RetiredStandingAgent, error) {
	p.reads++
	return []seam.RetiredStandingAgent{}, nil
}

func TestLifecyclePrimeMutationGuard(t *testing.T) {
	var logs bytes.Buffer
	probe := &lifecycleProbe{}
	base := context.Background()
	handler := Handler(Config{Lifetime: base, Agents: struct{ seam.StandingAgentEntries }{}, Lifecycle: probe,
		Log: slog.New(slog.NewTextHandler(&logs, nil))})
	caller := tools.ExecutionContext{OperationID: "op", StandingAgentID: seam.StandingAgentID,
		AcceptedOrigin: &seam.AcceptedOrigin{Kind: "work", Work: &seam.AcceptedWorkOrigin{OriginKind: "child", Producer: seam.WorkProducerIdentity{Kind: seam.DAGRunWorkProducerKind}}}}
	dag := tools.WithExecutionContext(tools.WithOrigin(base, tools.Origin{Kind: "work"}), caller)
	run := func(ctx context.Context, action string) tools.ToolResult {
		t.Helper()
		result, err := handler(ctx, tools.ToolCall{ID: "call", Arguments: json.RawMessage(`{"action":"` + action + `","standing_agent_id":"disposable"}`)})
		if err != nil {
			t.Fatal(err)
		}
		return result
	}
	for _, action := range []string{"retire", "restore"} {
		if result := run(dag, action); !result.IsError || !strings.Contains(result.Content, string(seam.CodeAgentProtected)) {
			t.Fatalf("%s from DAG: %+v", action, result)
		}
	}
	if read := run(dag, "retired"); read.IsError || probe.reads != 1 || probe.mutations != 0 {
		t.Fatalf("DAG read = %+v, probe = %+v", read, probe)
	}
	for _, key := range []string{"receipt=true", "provenance=dag_worker", "provenance_cause=delegated_work"} {
		if !strings.Contains(logs.String(), key) {
			t.Fatalf("missing %s in refusal receipts: %s", key, logs.String())
		}
	}

	caller.AcceptedOrigin = nil
	face := tools.WithExecutionContext(tools.WithOrigin(base, tools.Origin{Kind: seam.FaceOriginKind}), caller)
	face = seam.WithWriter(face, seam.WriterStamp{Kind: seam.WriterKindToolFace, FaceRole: string(seam.StandingAgentID), OperationID: "op"})
	if result := run(face, "restore"); result.IsError || probe.mutations != 1 {
		t.Fatalf("Prime face restore = %+v, probe = %+v", result, probe)
	}
}
