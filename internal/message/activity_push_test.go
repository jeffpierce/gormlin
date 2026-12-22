package message

import (
	"context"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// workProbe is a StateChangeSink that, like the page, reads the work count the moment a push arrives. A push sent
// while Authority.mu is held would deadlock the read, so it also proves the push comes after the unlock.
type workProbe struct {
	mu     sync.Mutex
	a      *Authority
	pushes []probePush
}

type probePush struct {
	topic seam.StateTopic
	scope string
	state seam.ActiveWorkState // the operation's state as read at the push; "" when it is not counted
	count int
}

func (p *workProbe) Changed(topic seam.StateTopic, scope string, _ int64) {
	push := probePush{topic: topic, scope: scope}
	if topic == seam.StateTopicGlobalWork {
		snapshot, err := p.a.ReadAllAgentWork(context.Background())
		if err == nil {
			push.count = len(snapshot.Operations)
			if push.count == 1 {
				push.state = snapshot.Operations[0].State
			}
		}
	}
	p.mu.Lock()
	p.pushes = append(p.pushes, push)
	p.mu.Unlock()
}

// since returns the pushes made after the first n, and the new length.
func (p *workProbe) since(n int) ([]probePush, int) {
	p.mu.Lock()
	defer p.mu.Unlock()
	return append([]probePush(nil), p.pushes[n:]...), len(p.pushes)
}

func attachProbe(a *Authority) *workProbe {
	p := &workProbe{a: a}
	a.SetStateChangeSink(p)
	return p
}

// lastWorkState is the state the page would have read at the last global_work push; ok is false when there was none.
func lastWorkState(pushes []probePush) (seam.ActiveWorkState, bool) {
	for i := len(pushes) - 1; i >= 0; i-- {
		if pushes[i].topic == seam.StateTopicGlobalWork {
			return pushes[i].state, true
		}
	}
	return "", false
}

func hasActivityPush(pushes []probePush, conversation string) bool {
	for _, p := range pushes {
		if p.topic == seam.StateTopicConversationActivity && p.scope == conversation {
			return true
		}
	}
	return false
}

func requirePushedState(t *testing.T, probe *workProbe, from int, want seam.ActiveWorkState, what string) int {
	t.Helper()
	pushes, next := probe.since(from)
	got, ok := lastWorkState(pushes)
	if !ok || got != want {
		t.Fatalf("%s: last global_work push read state %q (pushed=%v), want %q; pushes %+v", what, got, ok, want, pushes)
	}
	if !hasActivityPush(pushes, "conversation") {
		t.Fatalf("%s: conversation.activity was not pushed for the operation's conversation; pushes %+v", what, pushes)
	}
	return next
}

// F-01: an operator wait that starts and ends pushes global_work and the conversation's activity, and the read at
// each push already shows the new state.
func TestOperatorWaitPushesWorkStateEachWay(t *testing.T) {
	op, a := parkingOp()
	probe := attachProbe(a)
	complete, err := a.enterTool(op)(context.Background(), "ask-user", true)
	if err != nil {
		t.Fatal(err)
	}
	n := requirePushedState(t, probe, 0, seam.ActiveWorkOperatorWait, "wait parked")
	if err := complete(context.Background()); err != nil {
		t.Fatal(err)
	}
	requirePushedState(t, probe, n, seam.ActiveWorkRunning, "wait resolved")
}

// F-01: a running tool that parks on the person and resumes pushes both ways.
func TestParkedRunningToolPushesWorkState(t *testing.T) {
	op, a := parkingOp()
	probe := attachProbe(a)
	leave, _ := a.enterTool(op)(context.Background(), "mcp-call", false)
	resume, err := a.parkRunningTool(op)(context.Background(), "mcp-call")
	if err != nil {
		t.Fatal(err)
	}
	n := requirePushedState(t, probe, 0, seam.ActiveWorkOperatorWait, "tool parked")
	if err := resume(context.Background()); err != nil {
		t.Fatal(err)
	}
	requirePushedState(t, probe, n, seam.ActiveWorkRunning, "tool resumed")
	_ = leave(context.Background())
}

// F-01: a wait cancelled while queued behind another leaves the first wait standing and pushes nothing wrong; a
// wait cleared by the turn stopping pushes the cancelling state.
func TestStoppingAParkedWaitPushesCancelling(t *testing.T) {
	op, a := parkingOp()
	probe := attachProbe(a)
	if _, err := a.enterTool(op)(context.Background(), "ask-user", true); err != nil {
		t.Fatal(err)
	}
	n := requirePushedState(t, probe, 0, seam.ActiveWorkOperatorWait, "wait parked")
	if _, err := a.Cancel(context.Background(), "op"); err != nil {
		t.Fatal(err)
	}
	requirePushedState(t, probe, n, seam.ActiveWorkCancelling, "cancel requested")
}

// F-02: a Stop by id marks the operation cancelling and pushes it.
func TestStopLivePushesCancelling(t *testing.T) {
	a, _, op, _ := stopFixture(t, false, nil)
	op.journalAdmitted, op.standingAgentID, op.conversationID = true, "agent", "conversation"
	probe := attachProbe(a)
	if _, err := a.ControlLive(context.Background(), stopRequest("stop-1")); err != nil {
		t.Fatal(err)
	}
	requirePushedState(t, probe, 0, seam.ActiveWorkCancelling, "stop by id")
}

// F-02: shutdown's cancellation of every running operation pushes too.
func TestShutdownCancellationPushesCancelling(t *testing.T) {
	op, a := parkingOp()
	op.executionActive = true
	probe := attachProbe(a)
	a.requestShutdownCancellation()
	requirePushedState(t, probe, 0, seam.ActiveWorkCancelling, "shutdown cancellation")
}

// F-03: the last push before an operation finishes still counts it (the result frame's pushes come before finalize
// deletes it from the registry). finalize pushes again after the delete, so the read at that last push no longer
// counts the finished operation.
func TestFinalizePushesAfterTheOperationLeftTheRegistry(t *testing.T) {
	op, a := parkingOp()
	a.counts = map[seam.Outcome]int{}
	probe := attachProbe(a)
	a.notifyWork("conversation") // the result frame's push: the operation is still registered
	pushes, n := probe.since(0)
	if got, ok := lastWorkState(pushes); !ok || got != seam.ActiveWorkRunning {
		t.Fatalf("before finalize the page reads %q (pushed=%v), want running", got, ok)
	}
	a.finalize(&dispatchJob{op: op}, seam.OutcomeCompleted, nil)
	pushes, _ = probe.since(n)
	if len(pushes) == 0 {
		t.Fatal("finalize pushed nothing: the page's last read still counts the finished operation")
	}
	var last probePush
	for _, p := range pushes {
		if p.topic == seam.StateTopicGlobalWork {
			last = p
		}
	}
	if last.topic != seam.StateTopicGlobalWork || last.count != 0 {
		t.Fatalf("the last global_work push read %d operations, want 0; pushes %+v", last.count, pushes)
	}
	if !hasActivityPush(pushes, "conversation") {
		t.Fatalf("finalize did not push the conversation's activity; pushes %+v", pushes)
	}
}

// F-03: an admission released before dispatch leaves the registry and pushes.
func TestReleaseUndispatchedPushes(t *testing.T) {
	op, a := parkingOp()
	probe := attachProbe(a)
	a.releaseUndispatched(op)
	pushes, _ := probe.since(0)
	if len(pushes) == 0 || pushes[0].topic != seam.StateTopicGlobalWork || pushes[0].count != 0 {
		t.Fatalf("release pushes %+v, want a global_work push reading 0 operations", pushes)
	}
}

// Shutdown's release of unresolved work admissions pushes for each conversation.
func TestReleasePendingWorkOnShutdownPushes(t *testing.T) {
	op, a := parkingOp()
	op.pendingWork = &pendingWorkAttempt{job: &dispatchJob{op: op}, owner: &retainedWorkPermit{state: &retainedWorkFixture{}}}
	probe := attachProbe(a)
	a.releasePendingWorkOnShutdown()
	pushes, _ := probe.since(0)
	if len(pushes) == 0 {
		t.Fatal("releasing unresolved admissions pushed nothing")
	}
}
