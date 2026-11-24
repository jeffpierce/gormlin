package conversation

import (
	"context"
	"encoding/json"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A turn cut off by a process death leaves an admission line and nothing else;
// the boot sweep closes it once, and restore shows the input plus the outcome.
func TestSweepSettlesCutOffTurnOnce(t *testing.T) {
	ctx := context.Background()
	files, err := NewTranscriptFiles(t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	const conv = "conv-sweep"
	cut, done := seam.NewOpaqueID(), seam.NewOpaqueID()
	acceptedFor := func(op seam.OpaqueID) json.RawMessage {
		raw, _ := json.Marshal(seam.Accepted{Envelope: seam.Envelope{OperationID: op}, ConversationID: conv, State: seam.AcceptanceAccepted})
		return raw
	}
	for _, op := range []seam.OpaqueID{cut, done} {
		if _, err = files.AppendAdmission(ctx, conv, string(op), 1, acceptedFor(op), seam.AcceptedOrigin{Kind: "local-gui"}); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err = files.AppendMessage(ctx, Message{MessageID: "m1", ConversationID: conv, Content: json.RawMessage(`{"blocks":[]}`)}, 1, "user", string(done)); err != nil {
		t.Fatal(err)
	}
	// A completed fixture requires its pair and terminal result, not a lone input.
	if _, _, err = files.AppendMessage(ctx, Message{MessageID: "a1", ConversationID: conv, Content: json.RawMessage(`{"blocks":[]}`)}, 1, "assistant", string(done)); err != nil {
		t.Fatal(err)
	}
	terminal, _ := json.Marshal(seam.Result{Envelope: seam.Envelope{OperationID: done}, ConversationID: conv, MessageID: "m1",
		ConversationGeneration: 1, ConversationHeadID: "head-1", Outcome: seam.OutcomeCompleted})
	if _, err = files.AppendResult(ctx, conv, string(done), 1, terminal, nil, nil); err != nil {
		t.Fatal(err)
	}
	settled, failed, err := files.SettleUnfinishedAdmissions(ctx, func(string) bool { return false })
	if err != nil || settled != 1 || failed != 0 {
		t.Fatalf("first sweep settled=%d failed=%d err=%v", settled, failed, err)
	}
	if settled, _, _ = files.SettleUnfinishedAdmissions(ctx, func(string) bool { return false }); settled != 0 {
		t.Fatalf("second sweep settled %d, want 0", settled)
	}
	frames, err := historyFixtureTerminalFrames(t, files, conv)
	if err != nil || len(frames) != 2 || frames[0].EventKey != "accepted" || frames[1].EventKey != "result" || frames[1].OperationID != cut {
		t.Fatalf("restored frames = %+v err=%v", frames, err)
	}
	var result seam.Result
	if err = json.Unmarshal(frames[1].Payload, &result); err != nil || result.Outcome != seam.OutcomeInterrupted || result.Error == nil {
		t.Fatalf("restored result = %+v err=%v", result, err)
	}
}
