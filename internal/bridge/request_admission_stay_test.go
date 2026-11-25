package bridge

import (
	"context"
	"testing"
)

// A request captured while a close was in progress is live again after Stay:
// it is admitted on the new epoch instead of refused for the cancelled one.
func TestRequestCapturedDuringCloseIsLiveAfterStay(t *testing.T) {
	lanes := NewLanes(nil)
	defer func() { _ = lanes.Close(context.Background()) }()
	lanes.BeginReversibleClose()
	env := lanes.captureRequestFrom(Envelope{Kind: KindCommand, CorrelationID: "early"}, lanes.requestEpoch())
	if _, _, admitted := lanes.beginRequest(env); admitted {
		t.Fatal("request admitted while the close was still in progress")
	}
	lanes.ResumeAfterDeclinedClose()
	env, finish, admitted := lanes.beginRequest(env)
	if !admitted {
		t.Fatal("request captured before Stay was refused after Stay")
	}
	defer finish()
	if err := env.admission.ctx.Err(); err != nil {
		t.Fatalf("admitted request still carries the cancelled epoch: %v", err)
	}
}
