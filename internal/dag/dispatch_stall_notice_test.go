package dag

import (
	"errors"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stalledRun is a run of an agent in its Main whose first task was admitted
// more than the bound ago and never reached a provider.
func stalledRun(t *testing.T, caller string) (*retryFixture, seam.OpaqueID) {
	t.Helper()
	f := newRetryFixture(t)
	if _, err := f.s.conversations.SelectAgentRoute(f.ctx, seam.SelectAgentRouteCommand{CatalogActionOwner: seam.CatalogActionOwner{CommandID: seam.NewOpaqueID(), Endpoint: f.endpoint},
		StandingAgentID: f.parent.StandingAgentID, ConversationID: f.parent.ConversationID}); err != nil {
		t.Fatal(err)
	}
	attempt, _ := f.admit("task")
	f.s.started = time.Now().Add(-time.Hour)
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		_, a := r.attempt(attempt)
		a.AdmittedAt = time.Now().Add(-dispatchStallAfter - time.Minute).UTC().Format(time.RFC3339Nano)
		r.CallerOperationID = caller
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	return f, attempt
}

func (f *retryFixture) notices() []seam.InboxItem {
	f.t.Helper()
	items, err := f.s.conversations.PrepareInboxStart(f.ctx, f.parent.ConversationID)
	if err != nil {
		f.t.Fatal(err)
	}
	return items
}

// gormlin_bugs 94: an attempt that never starts is told to the parent once.
func TestAStalledAttemptIsToldOnce(t *testing.T) {
	f, attempt := stalledRun(t, "submit")
	for range 3 {
		if err := f.s.Reconcile(f.ctx, f.run); err != nil {
			t.Fatal(err)
		}
	}
	f.s.stall.warned = nil // what a restart forgets; the saved run remembers
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	items := f.notices()
	if len(items) != 1 || items[0].DAGHold == nil || items[0].DAGHold.Kind != seam.DAGNoticeStalled || items[0].DAGHold.AttemptID != attempt || items[0].Origin != seam.InboxOriginDAGHold {
		t.Fatalf("notices of a stalled attempt: %+v", items)
	}
	text := items[0].Content.Blocks[0].Text
	for _, want := range []string{"task task", "after 4m0s", "stays pending", "retry replaces", "cancel ends", "run_id=" + string(f.run), "task_id=task"} {
		if !strings.Contains(text, want) {
			t.Errorf("the notice does not say %q:\n%s", want, text)
		}
	}
	if run, err := f.state(); err != nil || len(run.HoldWakes) != 1 || run.task("task").State != "pending" || run.State != "running" {
		t.Fatalf("a stall is only told: %v %s", err, run.task("task").State)
	}
	if out, err := f.s.QueuePlainRetry(f.ctx, seam.DAGTaskCommand{Endpoint: f.endpoint, CommandID: "retry", Action: seam.DAGActionRetry, RunID: f.run, TaskID: "task"}); err != nil || out.Disposition != reasonRetryQueued {
		t.Fatalf("the retry the notice names: %+v %v", out, err)
	}
}

// Time in which Gormlin was closed is no wait for a start.
func TestTheStallClockStartsAgainWithGormlin(t *testing.T) {
	f, attempt := stalledRun(t, "submit")
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		_, a := r.attempt(attempt)
		a.AdmittedAt = time.Now().Add(-time.Hour).UTC().Format(time.RFC3339Nano)
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	f.logs.Reset()
	f.open()
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if run, err := f.state(); err != nil || len(run.HoldWakes) != 0 || strings.Contains(f.logs.String(), "dispatch stalled") {
		t.Fatalf("told right after the start: %v %+v", err, run.HoldWakes)
	}
	f.s.stall.mu.Lock()
	timer := f.s.stall.armed[attempt]
	f.s.stall.mu.Unlock()
	if timer == nil || !timer.Stop() {
		t.Fatal("the check is not armed for later")
	}
	f.s.started = time.Now().Add(-dispatchStallAfter - time.Second)
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	if run, err := f.state(); err != nil || len(run.HoldWakes) != 1 || !strings.Contains(run.HoldWakes[0].Text, "after 3m1s") {
		t.Fatalf("not told after three minutes: %v %+v", err, run.HoldWakes)
	}
}

// That nobody could be told is saved with the notice, so nothing logs it again, a restart included.
func TestAnAgentWithoutAMainIsLoggedOnce(t *testing.T) {
	f, _ := stalledRun(t, "submit")
	if err := f.s.mutate(f.run, func(r *runDoc) error {
		r.Parent.StandingAgentID = "agent:helper"
		r.oweNotice(seam.DAGNoticeStalled, r.task("task"), r.task("task").Current, 1, "It has not started.")
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	var logs strings.Builder
	revision := int64(0)
	for start := range 2 {
		f.open()
		f.s.conversations = conversation.NewStore(f.h, slog.New(slog.NewTextHandler(&logs, nil)))
		for range 2 {
			if err := f.s.DeliverParentNotices(f.ctx, f.run); !errors.Is(err, ErrParentHasNoMain) {
				t.Fatalf("start %d: %v", start, err)
			}
		}
		run, err := f.state()
		if err != nil || !run.HoldWakes[0].NoMain || run.HoldWakes[0].Admitted || (start > 0 && run.Revision != revision) {
			t.Fatalf("start %d: %v, revision %d after %d, %+v", start, err, run.Revision, revision, run.HoldWakes)
		}
		revision = run.Revision
	}
	if strings.Contains(logs.String(), "DAG hold inbox refused") { // the first write logged it
		t.Fatalf("logged again:\n%s", logs.String())
	}
}

// A run started by hand has no agent to tell, and is not written every pass.
func TestAStalledAttemptOfARunStartedByHandIsOnlyLogged(t *testing.T) {
	f, _ := stalledRun(t, "")
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	before, _ := f.state()
	if err := f.s.Reconcile(f.ctx, f.run); err != nil {
		t.Fatal(err)
	}
	after, _ := f.state()
	if len(f.notices()) != 0 || len(after.HoldWakes) != 0 || after.Revision != before.Revision || !strings.Contains(f.logs.String(), "DAG attempt dispatch stalled") {
		t.Fatalf("notices %d, saved %d, revision %d to %d", len(f.notices()), len(after.HoldWakes), before.Revision, after.Revision)
	}
}
