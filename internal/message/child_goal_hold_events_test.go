package message

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/goalruntime"
	"github.com/jeffpierce/gormlin/internal/goals"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestNativeChildSteerChecksGoalAfterReservation(t *testing.T) {
	r := childRedispatchRig(t)
	native := &lateChildSteer{
		steerNowProvider: steerNowProvider{canSteer: true, result: seam.ProviderLiveResult{Issued: true, Acknowledged: true}},
		pause:            func() { r.apply("pause-before-native-issue", seam.GoalPause) },
	}
	a, _ := steerNowFixture(&native.steerNowProvider)
	a.live.invocations["op"].handle = native
	a.inFlight["op"].conversationID = "child-conversation"
	a.goalExecutions = r.goals
	store := &childBoundaryInbox{goalAdmissionStore: r.store}
	a.store = store
	r.store.queue(seam.InboxItem{ItemID: "result", ConversationID: "child-conversation", State: seam.InboxStatePending,
		Origin: seam.InboxOriginWake, Content: seam.TextContent("child result"), ChildResult: &seam.InboxChildResult{ResultID: "result"}})
	st := &inboxSteerState{tried: map[seam.OpaqueID]bool{}}
	a.steerPendingInbox("child-conversation", "op", st)
	pending, _ := store.PrepareInboxStart(r.ctx, "child-conversation")
	if !native.called || len(native.texts) != 0 || len(pending) != 1 || pending[0].State != seam.InboxStatePending {
		t.Fatalf("apply=%v provider input=%q pending=%+v", native.called, native.texts, pending)
	}
	t.Log("goal paused inside Apply before issue, provider received no text, original result is pending")
}

type lateChildSteer struct {
	steerNowProvider
	pause  func()
	called bool
}

func (p *lateChildSteer) Apply(ctx context.Context, cmd seam.ProviderLiveCommand, before func(context.Context) error) (seam.ProviderLiveResult, error) {
	p.called = true
	p.pause()
	return p.steerNowProvider.Apply(ctx, cmd, before)
}

func (s *childBoundaryInbox) ListPendingInboxForConversation(ctx context.Context, conversation, _ seam.OpaqueID) ([]seam.InboxItem, error) {
	return s.PrepareInboxStart(ctx, conversation)
}

func (s *childBoundaryInbox) PrepareInboxSteer(_ context.Context, conv, _ seam.OpaqueID, id seam.OpaqueID) (seam.InboxItem, bool, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i, item := range s.items[conv] {
		if item.ItemID == id && item.State == seam.InboxStatePending {
			item.State = seam.InboxStatePreparing
			s.items[conv][i] = item
			return item, true, nil
		}
	}
	return seam.InboxItem{}, false, errors.New("no pending child result")
}

type observedStopHold struct {
	*goalruntime.Runtime
	seen     chan seam.GoalState
	restored <-chan struct{}
}

func (p *observedStopHold) HoldGoalChildConversation(ctx context.Context, conversation seam.OpaqueID) (seam.OpaqueID, seam.GoalState, bool, error) {
	id, state, held, err := p.Runtime.HoldGoalChildConversation(ctx, conversation)
	if state != seam.GoalStopping {
		select {
		case <-p.restored:
		case <-ctx.Done():
			return id, state, true, ctx.Err()
		}
	}
	select {
	case p.seen <- state:
	default:
	}
	return id, state, held, err
}

func TestFailedStopSignalsHeldChildInbox(t *testing.T) {
	r := childRedispatchRig(t)
	restored := make(chan struct{})
	spy := &observedStopHold{Runtime: r.goals, seen: make(chan seam.GoalState, 8), restored: restored}
	r.a.goalExecutions = spy
	marked, save := make(chan struct{}), make(chan struct{})
	t.Cleanup(func() {
		select {
		case <-save:
		default:
			close(save)
		}
	})
	ctx, cancel := context.WithTimeout(r.ctx, 10*time.Second)
	defer cancel()
	r.goals.SetStopEffectsContextFactory(func(ctx context.Context) (context.Context, func()) {
		close(marked)
		select {
		case <-save:
		case <-ctx.Done():
		}
		return ctx, func() {}
	})
	failed := make(chan error, 1)
	revision := r.accounting().Revision
	go func() {
		_, err := r.goals.ApplyGoal(ctx, seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: "stop-with-write-failure",
			GoalID: r.goal.GoalID, GoalRevision: revision, Action: seam.GoalStop}, childHoldOperator())
		failed <- err
	}()
	select {
	case <-marked:
	case <-ctx.Done():
		t.Fatal("Stop did not reach its in-flight mark")
	}
	coord, item := queueFrom(r, "child-conversation", "helper", seam.InboxOriginAgent, "")
	calls := r.adapter.callCount()
	r.a.startInboxTurn(coord)
	// The inbox and then the subscribed watcher must both see the transient Stop.
	for range 2 {
		select {
		case state := <-spy.seen:
			if state != seam.GoalStopping {
				t.Fatalf("in-flight Stop looked like %s", state)
			}
		case <-ctx.Done():
			t.Fatal("watcher left before observing the in-flight Stop")
		}
	}
	if got := r.adapter.callCount(); got != calls {
		t.Fatalf("provider received input before Stop settled: %d calls", got-calls)
	}
	history := filepath.Join(r.root, jobfiles.KindFolder(goals.KindGoal), string(r.goal.GoalID)+goals.HistoryExt)
	restoreHistory := obstructGoalHistory(t, history)
	close(save)
	select {
	case err := <-failed:
		if err == nil || !strings.Contains(err.Error(), filepath.Base(history)) {
			t.Fatalf("expected a goal history write failure, got %v", err)
		}
	case <-ctx.Done():
		t.Fatal("Stop did not return its save error")
	}
	restoreHistory()
	close(restored)
	waitTurn(r, "queued child work after Stop save failure")
	if r.adapter.callCount() != calls+1 || !slices.Equal(finishedItems(r), []seam.OpaqueID{item}) ||
		r.accounting().State != seam.GoalActive {
		t.Fatalf("Stop failure did not release the exact wake: calls=%d done=%v state=%s", r.adapter.callCount()-calls, finishedItems(r), r.accounting().State)
	}
	r.expect("failed Stop retains delegated charging", 3, 3300)
	t.Log("Stop's history write failed, its mark-clear signal delivered the queued wake once and charged the active goal")
}

func obstructGoalHistory(t *testing.T, path string) func() {
	t.Helper()
	backup := path + ".saved"
	if err := os.Rename(path, backup); err != nil {
		t.Fatal(err)
	}
	restored := false
	restore := func() {
		if restored {
			return
		}
		if err := os.Remove(path); err != nil && !errors.Is(err, os.ErrNotExist) {
			t.Fatal(err)
		}
		if err := os.Rename(backup, path); err != nil {
			t.Fatal(err)
		}
		restored = true
	}
	t.Cleanup(restore)
	if err := os.Mkdir(path, 0700); err != nil {
		t.Fatal(err)
	}
	return restore
}
