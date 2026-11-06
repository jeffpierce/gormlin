package message

import (
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/routing"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// No decision means no send: the cause reaches the chat and one WARN, and no member runs.
func TestPoolSendIsRefusedWhenTheDecisionModelCannotDecide(t *testing.T) {
	rig := newPoolRigDeciding(t, routing.OnFailureNext, &routing.DecideError{Cause: routing.DeciderUnreachable, Message: "Ollama could not be reached."}, "a", "b")
	accepted := rig.send(t, "hi")
	if accepted.State != seam.AcceptanceRejected {
		t.Fatalf("send was not refused: %+v", accepted)
	}
	select {
	case req := <-rig.dispatch:
		t.Fatalf("a member ran without a decision: %+v", req.Binding)
	case <-time.After(100 * time.Millisecond):
	}
	if !rig.logs.has("WARN", "routing: decision failed", "cause="+routing.DeciderUnreachable) || rig.logs.has("routing.choice") {
		t.Fatalf("missing decision-failure WARN, or a choice was logged: %v", rig.logs.lines)
	}
}
