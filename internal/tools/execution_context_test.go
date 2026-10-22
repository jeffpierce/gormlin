package tools

import (
	"context"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The Palace writer stamp is completed per call from the exact admitted
// attempt, keeps the standing-agent principal (not Origin.ID), and is absent
// when the host built no stamp.
func TestWithCallWriterCompletesTheStamp(t *testing.T) {
	base := ExecutionContext{OperationID: "op-1", Writer: seam.WriterStamp{Kind: seam.WriterKindLocalGUI, Principal: "agent-1", OperationID: "op-1"}}
	ctx := WithOrigin(context.Background(), Origin{Kind: "local-gui", ID: "attachment-9"})
	ctx = WithCallWriter(ctx, base, "attempt-3", "call-7", "model-x", "rt/inst")
	stamp, ok := seam.WriterFrom(ctx)
	if !ok || stamp.Principal != "agent-1" || stamp.Kind != seam.WriterKindLocalGUI || stamp.OperationID != "op-1" ||
		stamp.UsageAttemptID != "attempt-3" || stamp.Model != "model-x" || stamp.Route != "rt/inst" {
		t.Fatalf("stamp = %+v, ok %v", stamp, ok)
	}
	if got := ExecutionContextFrom(ctx); got.ToolCallID != "call-7" || got.UsageAttemptID != "attempt-3" {
		t.Fatalf("execution context = %+v", got)
	}

	// A native host tool reads model and route from the dispatch context.
	dispatch := WithExecutionContext(context.Background(), base)
	dispatch = WithAttemptProvenance(dispatch, "model-y", "rt2/inst2")
	hostCall := WithCallWriter(dispatch, ExecutionContextFrom(dispatch), "attempt-4", "call-8", "", "")
	if stamp, _ := seam.WriterFrom(hostCall); stamp.Model != "model-y" || stamp.Route != "rt2/inst2" || stamp.UsageAttemptID != "attempt-4" {
		t.Fatalf("host-tool stamp = %+v", stamp)
	}

	bare := WithCallWriter(context.Background(), ExecutionContext{}, "a", "c", "m", "r")
	if _, ok := seam.WriterFrom(bare); ok {
		t.Fatal("an execution with no host stamp must not manufacture one")
	}
}
