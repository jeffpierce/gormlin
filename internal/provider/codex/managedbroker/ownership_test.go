package managedbroker

import (
	"encoding/json"
	"io"
	"log/slog"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/provider/codex/appserver"
	"github.com/jeffpierce/gormlin/internal/provider/codex/managedprocess"
)

// These are construction checks for the shared wire/ownership contract. They
// neither launch a native process nor qualify actual provider behavior.
func ownershipFixture() *broker {
	c := &Coordinator{log: slog.New(slog.NewTextHandler(io.Discard, nil)), changed: make(chan struct{})}
	return &broker{owner: c, participants: make(map[*Participant]bool), threads: make(map[string]*Participant),
		fences: make(map[string]bool), tombstones: make(map[turnKey]bool), pendingTurns: make(map[string]*Participant), rejections: make(chan rejection, 128)}
}
func participantFixture(t *testing.T, b *broker, s Spec) *Participant {
	t.Helper()
	p, err := b.attachLocked(s)
	if err != nil {
		t.Fatal(err)
	}
	return p
}
func wireEvent(method, params string) managedprocess.Event {
	return managedprocess.Event{Method: method, Params: json.RawMessage(params)}
}

func TestCallbackReservationAndSingleUse(t *testing.T) {
	b := ownershipFixture()
	first := participantFixture(t, b, Spec{Kind: "dispatch"})
	for i := 1; i < maxParticipants; i++ {
		participantFixture(t, b, Spec{Kind: "dispatch"})
	}
	calls := 0
	reply, ok := b.reserveCallbackLocked(first, func(any, error) { calls++ })
	if !ok {
		t.Fatal("reserved first callback refused")
	}
	if _, ok = b.reserveCallbackLocked(first, func(any, error) {}); ok {
		t.Fatal("extra callback stole reserved sibling capacity")
	}
	var replies sync.WaitGroup
	replies.Add(2)
	for i := 0; i < 2; i++ {
		go func() { defer replies.Done(); reply(nil, nil) }()
	}
	replies.Wait()
	if calls != 1 || b.callbacks != 0 || len(first.callbacks) != 0 {
		t.Fatal("callback was reused or credit leaked")
	}
}

func TestExactStopNeverReceivesUsageOrCallbacks(t *testing.T) {
	b := ownershipFixture()
	owner := participantFixture(t, b, Spec{Kind: "dispatch", OperationID: "op", ThreadID: "thread"})
	owner.turn, owner.turnIssued = "turn", true
	stop := participantFixture(t, b, Spec{Kind: "stop", OperationID: "op", ThreadID: "thread", TurnID: "turn"})
	if !stop.ControlsLiveTurn() {
		t.Fatal("exact live stop did not attach")
	}
	if _, err := b.attachLocked(Spec{Kind: "stop", OperationID: "other", ThreadID: "thread", TurnID: "turn"}); err == nil {
		t.Fatal("mismatched operation controlled live owner")
	}
	b.routeLocked(wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"turn","tokenUsage":{}}`), false)
	callbackEvent := wireEvent(appserver.ReqToolCall, `{"threadId":"thread","turnId":"turn"}`)
	callbackEvent.Request = true
	callbackEvent.Reply = func(any, error) {}
	b.routeLocked(callbackEvent, false)
	if len(owner.events) != 2 || len(stop.events) != 0 {
		t.Fatal("usage/callback attribution crossed participant")
	}
	b.routeLocked(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"thread","turn":{"id":"turn","status":"interrupted"}}`), false)
	if !owner.terminalSeen || !stop.terminalSeen || len(stop.events) != 1 {
		t.Fatal("exact terminal was not copied")
	}
	if err := stop.admitRequestLocked(appserver.MethodThreadResume, "thread", "", ""); err == nil {
		t.Fatal("live stop could mutate owner through resume")
	}
}

func TestKnownThreadReadClaimsWithoutStartingTurn(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch"})
	if err := p.admitRequestLocked(appserver.MethodThreadRead, "thread", "", ""); err != nil {
		t.Fatal(err)
	}
	b.routeLocked(wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"old","tokenUsage":{}}`), false)
	if p.turnIssued || p.turn != "" || len(p.events) != 0 || !b.tombstones[turnKey{"thread", "old"}] {
		t.Fatal("historical usage became new attempt usage")
	}
	if err := p.admitRequestLocked(appserver.MethodTurnStart, "thread", "", ""); err != nil {
		t.Fatal(err)
	}
	b.routeLocked(wireEvent(appserver.NotifTurnStarted, `{"threadId":"thread","turn":{"id":"new","status":"inProgress"}}`), false)
	if err := p.completeStartLocked(appserver.MethodTurnStart, json.RawMessage(`{"turn":{"id":"new"}}`), nil); err != nil {
		t.Fatal(err)
	}
	if p.turn != "new" || b.pendingTurns["thread"] != nil {
		t.Fatal("reply did not reconcile provisional owner")
	}
}

func TestContextCompactionOwnsExactThreadAndCorrelatesServerTurn(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "context-compaction", OperationID: "compact-op", ThreadID: "thread", TurnID: "prior-turn"})
	if b.threads["thread"] != p {
		t.Fatal("context compaction did not acquire exact thread ownership")
	}
	if err := p.admitRequestLocked(appserver.MethodThreadCompactStart, "thread", "", ""); err != nil {
		t.Fatal(err)
	}
	b.routeLocked(wireEvent(appserver.NotifTurnStarted, `{"threadId":"thread","turn":{"id":"compaction-turn","status":"inProgress"}}`), false)
	if p.turn != "compaction-turn" || !p.turnIssued {
		t.Fatalf("server-created turn was not bound: turn=%q issued=%v", p.turn, p.turnIssued)
	}
	b.routeLocked(wireEvent(appserver.NotifItemCompleted, `{"threadId":"thread","turnId":"compaction-turn","item":{"id":"compact-item","type":"contextCompaction"}}`), false)
	b.routeLocked(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"thread","turn":{"id":"compaction-turn","status":"completed"}}`), false)
	if !p.terminalSeen || p.terminalStatus != "completed" || len(p.events) != 3 {
		t.Fatalf("matching compaction events not delivered: terminal=%v status=%q queued=%d", p.terminalSeen, p.terminalStatus, len(p.events))
	}
}

func TestContextCompactionMayResumeOnlyItsBoundSourceThread(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "context-compaction", OperationID: "compact-op", ThreadID: "thread", TurnID: "prior-turn"})
	if err := p.admitRequestLocked(appserver.MethodThreadResume, "thread", "", ""); err != nil {
		t.Fatalf("cold app-server source resume refused: %v", err)
	}
	if err := p.admitRequestLocked(appserver.MethodThreadSettingsUpdate, "thread", "", ""); err != nil {
		t.Fatalf("accepted source instruction refresh refused: %v", err)
	}
	if err := p.admitRequestLocked(appserver.MethodThreadResume, "other-thread", "", ""); err == nil {
		t.Fatal("compaction participant resumed an unrelated thread")
	}
}

func TestContextCompactionFailedTurnDoesNotPretendSuccess(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "context-compaction", OperationID: "compact-op", ThreadID: "thread", TurnID: "prior-turn"})
	if err := p.admitRequestLocked(appserver.MethodThreadCompactStart, "thread", "", ""); err != nil {
		t.Fatal(err)
	}
	b.routeLocked(wireEvent(appserver.NotifTurnStarted, `{"threadId":"thread","turn":{"id":"compaction-turn","status":"inProgress"}}`), false)
	b.routeLocked(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"thread","turn":{"id":"compaction-turn","status":"failed"}}`), false)
	if !p.terminalSeen || p.terminalStatus != "failed" {
		t.Fatal("failed compaction turn was not recorded as terminal failure")
	}
}

func TestReleasedUncertainOwnerCanObserveExactLateTerminal(t *testing.T) {
	b := ownershipFixture()
	p := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	p.turn, p.turnIssued = "turn", true
	b.fences["thread"] = true
	p.finishLocked()
	if b.threads["thread"] != p {
		t.Fatal("uncertain thread lost its owner")
	}
	b.routeLocked(wireEvent(appserver.NotifTurnCompleted, `{"threadId":"thread","turn":{"id":"turn","status":"interrupted"}}`), false)
	if b.fences["thread"] || b.threads["thread"] != nil || !p.terminalSeen {
		t.Fatal("exact late terminal failed to reconcile")
	}
	next := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "thread"})
	b.routeLocked(wireEvent(appserver.NotifTokenUsage, `{"threadId":"thread","turnId":"turn","tokenUsage":{}}`), false)
	if len(next.events) != 0 {
		t.Fatal("late old usage reached new operation")
	}
}

func TestExistingThreadStartedDoesNotStealProvisionalNewThread(t *testing.T) {
	b := ownershipFixture()
	existing := participantFixture(t, b, Spec{Kind: "dispatch", ThreadID: "existing"})
	pending := participantFixture(t, b, Spec{Kind: "dispatch"})
	b.pendingThread = pending
	b.routeLocked(wireEvent(appserver.NotifThreadStarted, `{"thread":{"id":"existing"}}`), false)
	if pending.thread != "" || len(existing.events) != 1 {
		t.Fatal("resume event stole pending start")
	}
	b.routeLocked(wireEvent(appserver.NotifThreadStarted, `{"thread":{"id":"new"}}`), false)
	if pending.thread != "new" {
		t.Fatal("new thread did not bind provisional owner")
	}
}
