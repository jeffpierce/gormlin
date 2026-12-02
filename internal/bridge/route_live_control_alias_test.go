package bridge

import (
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A steer read back from the authority's own record shares its Result pointer;
// trimming the reply must not strip the retained record (gormlin_bugs:522 item 5).
func TestTrimLiveControlReplyLeavesRetainedCommandResultIntact(t *testing.T) {
	retained := &seam.LiveControlResult{State: "settled", Reason: "steer_delivered", TerminalStatus: "ok", ReturnedTurnID: "turn-1",
		Failure: &seam.LiveControlFailure{}, SteerDelivery: &seam.QueuedSteerDelivery{}, Target: seam.LiveControlTarget{OperationID: "op"}}
	command := seam.LiveControlCommand{CommandID: "cmd", Text: "keep going", Result: retained}
	replyCommand := command // executeLiveControl hands the reply its own copy of the command struct
	reply := liveControlReply{CommandID: "cmd", Command: &replyCommand}

	trimLiveControlReply(&reply)

	if reply.Command.Result == retained || reply.Command.Result.Reason != "" || reply.Command.Result.SteerDelivery != nil || reply.Command.Text != "" {
		t.Fatalf("reply was not trimmed on a copy: %+v", reply.Command)
	}
	if retained.Reason != "steer_delivered" || retained.TerminalStatus != "ok" || retained.ReturnedTurnID != "turn-1" ||
		retained.Failure == nil || retained.SteerDelivery == nil || retained.Target.OperationID != "op" {
		t.Fatalf("trimming the reply changed the retained command result: %+v", retained)
	}
	if command.Text != "keep going" {
		t.Fatalf("trimming the reply changed the caller's command text")
	}
}
