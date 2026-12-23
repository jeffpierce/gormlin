package dagcontrol_test

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
	"github.com/jeffpierce/gormlin/internal/tools"
)

// Text that opened a task's next turn was given to the worker. A restart
// during that turn must not give it again, in a turn outside the task.
func TestTypedTextThatOpenedATurnIsDeliveredOnce(t *testing.T) {
	if !ownProcess(t) {
		return
	}
	r, id := afterRestart(t, "typed", []reply{{text: "Must not run."}})
	r.untilState(id, "play", "interrupted")
	r.until("the queue to come back", func() bool { return strings.Contains(r.logs.String(), "msg=conversation.inbox.restored") })
	time.Sleep(500 * time.Millisecond) // an item that came back starts its turn at once
	wantTurns(t, r, "play", 0)
}

func TestTypedTextBetweenTurnsIsSettledWhenTheProviderTakesIt(t *testing.T) {
	held, release := &heldTurns{}, make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later."}, {calls: []seam.ToolCall{complete("Renamed it.")}, wait: release}, {text: "Done."}}}, func(r *turnRig) { r.turns = held })
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the gap between turns", held.wasAsked)
	r.steer("play", "RENAME THE TABLE ONCE.")
	held.release()
	r.conversations.SignalTaskTurn()
	r.until("the second turn", func() bool { return len(r.provider.seen("play")) == 2 })
	r.until("the text to be settled while that turn runs", func() bool {
		return strings.Contains(r.logs.String(), "msg=conversation.inbox.delivery ") && strings.Contains(r.logs.String(), "state=delivered")
	})
	close(release)
	r.untilState(id, "play", "completed")
	if turns := wantTurns(t, r, "play", 2); !strings.Contains(turns[1].input, "RENAME THE TABLE ONCE.") || !tools.IsJobsWorker(turns[1].origin) {
		t.Fatalf("second turn = %+v", turns[1])
	}
}

// An answer that came after the worker's turn had ended goes with whatever
// opens the next turn, and only with that one.
func TestALateHoldAnswerGoesWithAWaitingSteer(t *testing.T) {
	held, release := &heldTurns{}, make(chan struct{})
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "I asked.", wait: release}, {text: "Read both."}, {calls: []seam.ToolCall{complete("Did both.")}}, {text: "Done."}}},
		func(r *turnRig) { r.turns, r.parked = held, "hold-call" })
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the first turn", func() bool {
		return len(r.provider.seen("play")) == 1 && r.task(id, "play").Attempts[0].OperationID != ""
	})
	attempt := r.task(id, "play").Attempts[0]
	if _, err := r.store.BeginHold(r.ctx, seam.DAGWorkerIdentity{OperationID: attempt.OperationID, ToolCallID: r.parked, StandingAgentID: seam.StandingAgentID,
		ConfigRevision: seam.ConfigRevisionInt(int64(attempt.ConfigRevision)), Origin: *r.provider.seen("play")[0].origin}, seam.DAGHoldRequest{Question: "Which colour?"}); err != nil {
		t.Fatal(err)
	}
	close(release)
	r.until("the gap between turns", held.wasAsked)
	ruling, err := r.store.RuleHold(r.ctx, seam.DAGHoldRulingCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), TraceID: seam.NewOpaqueID(), RunID: id, TaskID: r.task(id, "play").TaskID, Action: "reply", Reply: "Use the blue one."})
	if err != nil || !ruling.Applied {
		t.Fatalf("ruling = %+v, %v", ruling, err)
	}
	r.steer("play", "Also update the docs.")
	held.release()
	r.conversations.SignalTaskTurn()
	r.untilState(id, "play", "completed")
	turns := wantTurns(t, r, "play", 3)
	for _, want := range []string{"Your task_hold was answered after your turn ended: Use the blue one.", "Also update the docs."} {
		if strings.Count(turns[1].input, want) != 1 || strings.Contains(turns[2].input, want) {
			t.Fatalf("%q belongs to the second turn, once: %q, then %q", want, turns[1].input, turns[2].input)
		}
	}
	transcript, err := r.conversations.LoadTranscript(r.ctx, turns[1].conversation)
	if err != nil || len(transcript.Entries) != 3 || len(transcript.Entries[1].InboxItems) != 2 {
		t.Fatalf("the chat does not keep both as input of the second turn: %v, %+v", err, transcript.Entries)
	}
}

// A note about an unseen image goes with the host's message, not instead of it.
func TestAnImageNoteGoesWithTheHostsMessage(t *testing.T) {
	held := &heldTurns{}
	r := openTurnRig(t, t.TempDir(), map[string][]reply{"play": {{text: "Later."}, {calls: []seam.ToolCall{complete("Finished.")}}, {text: "Done."}}}, func(r *turnRig) { r.turns = held })
	id := r.submit(seam.DAGTaskSpec{Key: "play"})
	r.until("the gap between turns", held.wasAsked)
	if status, err := r.messages.QueueImagePresentationNotice(r.ctx, r.worker("play"), "Host: the operator did not see image one.png.", "digest", "cause"); err != nil || status != "queued" {
		t.Fatalf("image note: %s, %v", status, err)
	}
	held.release()
	r.conversations.SignalTaskTurn()
	r.untilState(id, "play", "completed")
	if turns := wantTurns(t, r, "play", 2); !strings.Contains(turns[1].input, "did not see image one.png") || !strings.Contains(turns[1].input, stillOpen) {
		t.Fatalf("second turn = %+v", turns[1])
	}
}

// worker is the conversation of a task's worker as an open chat.
func (r *turnRig) worker(key string) seam.AttachmentCoordinate {
	r.t.Helper()
	opened, err := r.conversations.ResumeConversation(r.ctx, seam.ResumeConversationCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: r.endpoint}, ConversationID: r.provider.seen(key)[0].conversation})
	if err != nil {
		r.t.Fatal(err)
	}
	return seam.AttachmentCoordinate{Endpoint: r.endpoint, AttachmentID: opened.Attachment.AttachmentID, AttachmentRevision: opened.Attachment.Revision, ConversationID: opened.Conversation.ConversationID}
}
