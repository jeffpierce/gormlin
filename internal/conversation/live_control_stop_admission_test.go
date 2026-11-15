package conversation

import (
	"context"
	"io"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// These fixtures use only the in-process flight store. No network or provider
// process is reachable from this path.
func TestStopIntentCanOutliveStaleUsageAndFencesOtherOwners(t *testing.T) {
	previous := processFlight
	processFlight = &flightMemory{live: map[seam.OpaqueID]*liveRecord{}}
	t.Cleanup(func() { processFlight = previous })
	s := &Store{log: slog.New(slog.NewTextHandler(io.Discard, nil))}
	actor := seam.LiveControlActor{PrincipalID: "principal", Endpoint: &seam.SurfaceEndpoint{PrincipalID: "principal"}}
	target := seam.LiveControlTarget{PrincipalID: "principal", OperationID: "operation", AcceptedCommandID: "accept", AcceptedReceiptID: "receipt", BootEpoch: "boot", MessageID: "message", UsageAttemptID: "old-attempt", ControlGeneration: 1, Conversation: seam.ConversationCoordinate{ConversationID: "conversation", StandingAgentID: "agent", HeadID: "head"}}
	req := seam.LiveControlBegin{CommandID: "stop", Actor: actor, Target: target, Action: seam.LiveControlStop}
	cmd, err := s.Begin(context.Background(), req)
	if err != nil || cmd.State != seam.LiveControlIntentRecorded || cmd.Target.UsageAttemptID != "old-attempt" {
		t.Fatalf("stale attempt prevented recording Stop: %+v %v", cmd, err)
	}
	if _, err = s.Begin(context.Background(), req); err == nil {
		t.Fatal("a second admission reused the same command identity")
	}
	loaded, err := s.Load(context.Background(), actor, req.CommandID)
	if err != nil || loaded.ReceiptID != cmd.ReceiptID || !reflect.DeepEqual(loaded.Target, cmd.Target) {
		t.Fatalf("readback changed original intent: %+v %v", loaded, err)
	}
	other := target
	other.OperationID = "other-operation"
	if _, err = s.Reserve(context.Background(), actor, req.CommandID, other); err == nil {
		t.Fatal("different operation reserved the Stop")
	}
	loaded, err = s.Load(context.Background(), actor, req.CommandID)
	if err != nil || loaded.State != seam.LiveControlRefused || loaded.Result == nil || !loaded.Result.NoEffect {
		t.Fatalf("mismatched owner left a reservable intent: %+v %v", loaded, err)
	}
	if _, err = s.Reserve(context.Background(), actor, req.CommandID, target); err == nil {
		t.Fatal("refused mismatched intent became reservable again")
	}
}

func TestLiveStopOwnerComparisonFencesIdentity(t *testing.T) {
	target := seam.LiveControlTarget{PrincipalID: "p", OperationID: "op", TraceID: "trace", AcceptedCommandID: "command", AcceptedReceiptID: "receipt", BootEpoch: "boot", MessageID: "message", MessageGeneration: 3, Conversation: seam.ConversationCoordinate{ConversationID: "conversation", HeadID: "head"}}
	progress := target
	progress.UsageAttemptID, progress.ControlGeneration = "new-attempt", 9
	if !seam.SameLiveStopOwner(target, progress) {
		t.Fatal("normal progress changed owner")
	}
	for _, change := range []func(*seam.LiveControlTarget){
		func(x *seam.LiveControlTarget) { x.OperationID = "other" },
		func(x *seam.LiveControlTarget) { x.PrincipalID = "other" },
		func(x *seam.LiveControlTarget) { x.Conversation.ConversationID = "other" },
		func(x *seam.LiveControlTarget) { x.AcceptedReceiptID = "other" },
		func(x *seam.LiveControlTarget) { x.BootEpoch = "other" },
	} {
		other := target
		change(&other)
		if seam.SameLiveStopOwner(target, other) {
			t.Fatalf("accepted different owner: %+v", other)
		}
	}
}
