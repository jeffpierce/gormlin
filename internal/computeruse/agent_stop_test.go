package computeruse

import (
	"context"
	"testing"
)

func TestAgentStopAllowsFreshSessionButOperatorStopStillRevokes(t *testing.T) {
	service, _ := newRecoveryService(t, &activateRecoveryBackend{})
	owner := Owner{OperationID: "same-operation", ConversationID: "same-conversation", AgentID: "same-agent", HumanInputID: "same-human-input"}
	done := make(chan struct{})
	ctx := context.Background()
	if out, err := service.Execute(ctx, owner, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("start: %+v, %v", out, err)
	}
	first := service.Status()
	if out, err := service.Execute(ctx, owner, done, Request{Action: "stop"}); err != nil || !out.OK {
		t.Fatalf("agent stop: %+v, %v", out, err)
	}
	if state := service.Status(); state.Status != "stopped" || state.Reason != "agent_finished" {
		t.Fatalf("agent stop state: %+v", state)
	}
	if out, err := service.Execute(ctx, owner, done, Request{Action: "start"}); err != nil || !out.OK {
		t.Fatalf("fresh start after agent stop: %+v, %v", out, err)
	}
	if state := service.Status(); state.Generation != first.Generation+1 || state.SessionID == first.SessionID {
		t.Fatalf("restart did not mint a fresh session: %+v", state)
	}
	if err := service.Stop(ctx, "operator_escape"); err != nil {
		t.Fatal(err)
	}
	if out, err := service.Execute(ctx, owner, done, Request{Action: "start"}); err != nil || out.Cause != "operator_stopped_operation" {
		t.Fatalf("operator revocation was bypassed: %+v, %v", out, err)
	}
}
