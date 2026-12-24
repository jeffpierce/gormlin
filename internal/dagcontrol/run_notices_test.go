package dagcontrol_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const holdCall = `{"action":"task_hold","question":"Which port?","evidence":"Both are free."}`

// gormlin_bugs 525: a hold whose notice the inbox refused is told later.
func TestARefusedHoldNoticeIsDeliveredOnALaterPass(t *testing.T) {
	ask := make(chan struct{})
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{wait: ask, calls: []seam.ToolCall{call("dag", holdCall)}}}}, inFolder(""))
	id := r.submitFromMain(nil, "play")
	r.until("the worker's turn", func() bool { return len(r.provider.seen("play")) == 1 })
	allow, refused := r.refuseInbox(), time.Now()
	close(ask)
	// Wait until nothing in the run wakes a pass any more: only the retry does.
	r.until("a refusal, then quiet", func() bool {
		tries := len(r.logged("DAG hold inbox refused", "kind=hold"))
		time.Sleep(700 * time.Millisecond)
		return tries > 0 && tries == len(r.logged("DAG hold inbox refused", "kind=hold"))
	})
	for _, want := range []string{"run_id=" + string(id), "attempt_id=" + string(r.task(id, "play").CurrentAttemptID), "cause=storage_error", "inbox_queue.jsonl"} {
		if len(r.logged("DAG hold inbox refused", want)) == 0 {
			t.Errorf("the refusal does not name %q", want)
		}
	}
	if warned := r.logged("level=WARN", "DAG hold inbox refused"); len(warned) != 1 {
		t.Errorf("one streak of refusals warned %d times", len(warned))
	}
	if tries := r.logged("DAG hold inbox refused", "kind=hold"); len(tries) > 6 {
		t.Errorf("the refusals wake each other: %d in %s", len(tries), time.Since(refused))
	}
	allow()
	r.wantNotice("Which port?", "Both are free.", "rule_hold")
	if n := len(r.logged("DAG hold inbox enqueued", "kind=hold")); n != 1 {
		t.Fatalf("admitted %d times", n)
	}
}

// A hold that was ruled before its notice got in is not told any more.
func TestAClosedHoldIsNotToldLater(t *testing.T) {
	ask := make(chan struct{})
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{wait: ask, calls: []seam.ToolCall{call("dag", holdCall)}}, {calls: []seam.ToolCall{complete("Used 8080.")}}, {text: "Done."}}}, inFolder(""))
	id := r.submitFromMain(nil, "play")
	r.until("the worker's turn", func() bool { return len(r.provider.seen("play")) == 1 })
	allow := r.refuseInbox()
	close(ask)
	r.until("a refusal", func() bool { return len(r.logged("DAG hold inbox refused", "kind=hold")) >= 1 })
	r.ruleHold(id, "8080")
	allow()
	r.untilState(id, "play", "completed")
	r.until("the result", func() bool { return len(r.noticesRead(r.parent.ConversationID, "Used 8080.")) == 1 })
	if n := len(r.logged("DAG hold inbox enqueued")); n != 0 {
		t.Fatalf("a ruled hold was told %d times", n)
	}
}

// A hold that was ruled while its notice waited behind the parent's own turn is
// taken back: the parent gets the result and no turn about the hold.
func TestAHoldRuledWhileItsNoticeIsQueuedIsNotTold(t *testing.T) {
	busy := make(chan struct{})
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"parent": {{wait: busy, text: "Started."}},
		"play": {{calls: []seam.ToolCall{call("dag", holdCall)}}, {calls: []seam.ToolCall{complete("Used 8080.")}}, {text: "Done."}}}, inFolder(""))
	id := r.submitFromMain(nil, "play")
	r.until("the queued notice", func() bool { return len(r.logged("DAG hold inbox enqueued", "kind=hold")) == 1 })
	r.ruleHold(id, "8080")
	close(busy)
	r.untilState(id, "play", "completed")
	r.until("the result", func() bool { return len(r.noticesRead(r.parent.ConversationID, "Used 8080.")) == 1 })
	if told, back := r.noticesRead(r.parent.ConversationID, "Which port?"), r.logged("DAG hold inbox notice taken back", "run_id="+string(id)); len(told) != 0 || len(back) != 1 {
		t.Fatalf("told %q, taken back %q", told, back)
	}
}

// A steer that withdraws the hold while its notice is queued takes the notice
// back the same way.
func TestAHoldWithdrawnBySteerWhileItsNoticeIsQueuedIsNotTold(t *testing.T) {
	busy := make(chan struct{})
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"parent": {{wait: busy, text: "Started."}},
		"play": append([]reply{{calls: []seam.ToolCall{call("dag", holdCall)}}}, finishesNewWay()...)}, inFolder(""))
	id := r.submitFromMain(nil, "play")
	r.until("the queued notice", func() bool { return len(r.logged("DAG hold inbox enqueued", "kind=hold")) == 1 })
	s := &steerRig{turnRig: r}
	s.steers(s.operation(id, "play"), newWay)
	close(busy)
	r.untilState(id, "play", "completed")
	r.until("the result", func() bool { return len(r.noticesRead(r.parent.ConversationID, "Did it the new way.")) == 1 })
	if told, back := r.noticesRead(r.parent.ConversationID, "Which port?"), r.logged("DAG hold inbox notice taken back", "run_id="+string(id)); len(told) != 0 || len(back) != 1 {
		t.Fatalf("told %q, taken back %q", told, back)
	}
	if turns := wantTurns(t, r, "play", 2); !strings.Contains(turns[1].input, newWay) {
		t.Fatalf("second turn = %+v", turns[1])
	}
}

// Main moves while the notice waits in the old Main: the new Main gets it.
func TestANoticeFollowsMain(t *testing.T) {
	ask, busy := make(chan struct{}), make(chan struct{})
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"parent": {{wait: busy, text: "Started."}}, "play": {{wait: ask, calls: []seam.ToolCall{call("dag", holdCall)}}}}, inFolder(""))
	r.submitFromMain(nil, "play")
	r.until("the worker's turn", func() bool { return len(r.provider.seen("play")) == 1 })
	close(ask)
	old := r.parent.ConversationID
	r.until("the notice in the old Main", func() bool { return len(r.logged("DAG hold inbox enqueued", "conversation_id="+string(old))) == 1 })
	next := r.newMain()
	close(busy)
	r.until("the notice in the new Main", func() bool {
		return len(r.logged("DAG hold inbox enqueued", "conversation_id="+string(next.ConversationID))) == 1
	})
	time.Sleep(200 * time.Millisecond)
	if read, all := r.noticesRead(old, "Which port?"), r.logged("DAG hold inbox enqueued"); len(read) != 0 || len(all) != 2 {
		t.Fatalf("the old Main read %d notices, %d were admitted", len(read), len(all))
	}
}

// gormlin_bugs 447: the task is held, the parent is told, Retry starts it.
func TestATaskHeldForItsWorktreeIsToldAndRetried(t *testing.T) {
	dir, git := repository(t)
	git("config", "--global", "filter.fail.smudge", "false")
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}}}, inFolder(dir))
	id := r.submitFromMain(nil, "play")
	r.untilState(id, "play", "held")
	r.wantNotice("could not be made", "smudge filter", "retry", "cancel", "run_id="+string(id), "task_id="+string(r.task(id, "play").TaskID))
	time.Sleep(1500 * time.Millisecond)
	if err := r.store.Reconcile(r.ctx, id); err != nil {
		t.Fatal(err)
	}
	if n := len(r.logged("git worktree add failed")); n != 1 {
		t.Fatalf("the add ran %d times without a Retry", n)
	}
	// A retry that fails the same way is a new hold, told again.
	if out, err := r.control(id, "play", seam.DAGActionRetry); err != nil || out.Disposition != "retry_queued" {
		t.Fatalf("retry: %+v %v", out, err)
	}
	r.until("the second notice", func() bool { return len(r.noticesRead(r.parent.ConversationID, "could not be made")) == 2 })
	git("config", "--global", "filter.fail.smudge", "cat")
	command := seam.DAGTaskCommand{Endpoint: r.endpoint, CommandID: seam.NewOpaqueID(), Action: seam.DAGActionRetry, RunID: id, TaskID: r.task(id, "play").TaskID}
	first, err := r.service.ControlDAG(r.ctx, command)
	if err != nil || first.Disposition != "retry_queued" || first.ReceiptID == "" {
		t.Fatalf("retry: %+v %v", first, err)
	}
	if again, err := r.service.ControlDAG(r.ctx, command); err != nil || again.ReceiptID != first.ReceiptID {
		t.Fatalf("the same retry sent again: %+v %v", again, err)
	}
	r.untilState(id, "play", "completed")
	wantTurns(t, r, "play", 1)
}

func TestATaskHeldForItsWorktreeIsCancelled(t *testing.T) {
	dir, git := repository(t)
	git("config", "--global", "filter.fail.smudge", "false")
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {}}, inFolder(dir))
	id := r.submitFromMain(nil, "play")
	r.untilState(id, "play", "held")
	if out, err := r.control(id, "play", seam.DAGActionCancel); err != nil || out.Disposition != "cancelled" {
		t.Fatalf("cancel: %+v %v", out, err)
	}
	r.until("the end of the run", func() bool { return r.run(id).State == "cancelled" })
}

// gormlin_bugs 104: finished work that was not offered is told, with where it is.
func TestAFailedReviewOfferIsTold(t *testing.T) {
	dir, git := repository(t)
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{"play": {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}}}, inFolder(dir))
	var allow func()
	head := r.failTheOffer(git, func() { allow = r.refuseInbox() })
	id := r.submitFromMain(nil, "play")
	r.until("the failed offer", func() bool {
		wt := r.task(id, "play").Attempts
		return len(wt) == 1 && wt[0].Worktree != nil && wt[0].Worktree.State == "offer_failed"
	})
	r.until("a refusal, and the run finished", func() bool {
		return len(r.logged("DAG hold inbox refused", "kind=review_offer_failed")) >= 2 && r.run(id).State == "completed"
	})
	allow()
	r.wantNotice("nothing was offered for review", "its work is kept", "branch changed", r.task(id, "play").Attempts[0].Worktree.Branch, *head)
}

// A restart keeps what is owed, and does not tell again what was told.
func TestAnOwedNoticeSurvivesARestart(t *testing.T) {
	root := filepath.Join(t.TempDir(), "data")
	dir, git := repository(t)
	git("config", "--global", "filter.fail.smudge", "false")
	for _, process := range []string{"notice-refused", "notice-told", "notice-quiet", "notice-known"} {
		if process == "notice-known" {
			forgetAdmissions(t, root)
		}
		run := exec.Command(os.Args[0], "-test.run=^$")
		run.Env = append(os.Environ(), restartRoot+"="+root, restartWhen+"="+process, noticeWorkspace+"="+dir)
		if out, err := run.CombinedOutput(); err != nil {
			t.Fatalf("%s: %v\n%s", process, err, out)
		}
	}
}

const noticeWorkspace = "GORMLIN_NOTICE_WORKSPACE"

var admittedMark = regexp.MustCompile(`,\s*"admitted":\s*true`)

// forgetAdmissions leaves the run as a crash between the inbox write and the run
// write does: the parent was told, the run still owes the notice.
func forgetAdmissions(t *testing.T, root string) {
	t.Helper()
	files, _ := filepath.Glob(filepath.Join(root, "jobs", "dag", "*.json"))
	for _, file := range files {
		raw, err := os.ReadFile(file)
		if err != nil || !admittedMark.Match(raw) {
			t.Fatalf("no admitted notice in %s: %v", file, err)
		}
		if err = os.WriteFile(file, admittedMark.ReplaceAll(raw, nil), 0o600); err != nil {
			t.Fatal(err)
		}
	}
	if len(files) != 1 {
		t.Fatalf("run files: %v", files)
	}
}

// noticeProcess is one Gormlin process over a run held for its worktree.
func noticeProcess(t testing.TB, root, stage string) {
	queue := filepath.Join(root, "context", "inbox_queue.jsonl")
	if stage == "notice-told" {
		if err := os.Remove(queue); err != nil {
			t.Fatal(err)
		}
	}
	r := openTurnRig(t, root, map[string][]reply{"play": {}}, inFolder(os.Getenv(noticeWorkspace)), removeMain(stage))
	switch stage {
	case "notice-unread":
		r.provider.script["parent"] = []reply{{wait: make(chan struct{})}} // Main never gets to read it
		r.submitFromMain(nil, "play")
		r.until("the notice in Main", func() bool { return len(r.logged("DAG hold inbox enqueued", "kind=worktree_hold")) == 1 })
	case "notice-archive", "notice-delete":
		// This rig's new Main has no model to read it with, so the queue is the end.
		r.until("the notice in the new Main", func() bool {
			return len(r.logged("DAG hold inbox enqueued", "kind=worktree_hold", "conversation_id="+string(r.parent.ConversationID))) == 1
		})
		time.Sleep(200 * time.Millisecond)
		if told := r.logged("DAG hold inbox enqueued"); len(told) != 1 || len(r.logged("DAG hold notice handed back to its run")) != 1 {
			t.Fatalf("told again: %s", strings.Join(told, "\n"))
		}
	case "notice-refused":
		r.submitFromMain(func() { r.refuseInbox() }, "play")
		r.until("a refusal", func() bool { return len(r.logged("DAG hold inbox refused", "kind=worktree_hold")) >= 1 })
	case "notice-told":
		runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
		if err != nil || len(runs) != 1 {
			t.Fatal(err)
		}
		r.parent.ConversationID = runs[0].Parent.ConversationID
		r.wantNotice("could not be made", "smudge filter")
	case "notice-main-moved":
		r.newMain()
	case "notice-main-archived":
		route, err := r.conversations.ReadAgentRoute(r.ctx, seam.StandingAgentID)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = r.conversations.ArchiveConversation(r.ctx, seam.ConversationArchiveCommand{ConversationID: route.Target.ConversationID, By: "operator"}); err != nil {
			t.Fatal(err)
		}
	case "notice-known":
		// It was told and read before, though the run does not say so.
		r.until("the check", func() bool { return len(r.logged("DAG hold inbox already has this notice")) == 1 })
		if got := r.logged("DAG hold inbox enqueued"); len(got) != 0 {
			t.Fatalf("told again: %s", strings.Join(got, "\n"))
		}
	case "notice-quiet":
		r.until("the first pass", func() bool { return len(r.logged("unit_kind=dag.pass", "fields.next=sweep_end")) >= 1 })
		time.Sleep(time.Second)
		if got := r.logged("DAG hold inbox"); len(got) != 0 {
			t.Fatalf("told again: %s", strings.Join(got, "\n"))
		}
	}
	if err := r.homes.Jobs.FlushActiveSet(10 * time.Second); err != nil {
		t.Fatal(err)
	}
	os.Exit(0)
}
