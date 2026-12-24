package dagcontrol_test

import (
	"os"
	"os/exec"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Main is archived or deleted while the notice waits in it: the agent's new
// Main gets it. Each case is a second process, which removes Main before
// anything can start a turn there.
func TestANoticeOutlivesItsMain(t *testing.T) {
	for _, action := range []string{"notice-archive", "notice-delete"} {
		t.Run(action, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "data")
			dir, git := repository(t)
			git("config", "--global", "filter.fail.smudge", "false")
			for _, process := range []string{"notice-unread", action} {
				run := exec.Command(os.Args[0], "-test.run=^$")
				run.Env = append(os.Environ(), restartRoot+"="+root, restartWhen+"="+process, noticeWorkspace+"="+dir)
				if out, err := run.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", process, err, out)
				}
			}
		})
	}
}

// gormlin_bugs 768: Main read the notice, the run could not save that, and Main
// is another conversation at the next start. The new Main is not told again,
// also when the old one is archived.
func TestANoticeReadInAFormerMainIsNotToldAgain(t *testing.T) {
	for _, action := range []string{"notice-main-moved", "notice-main-archived"} {
		t.Run(action, func(t *testing.T) {
			root := filepath.Join(t.TempDir(), "data")
			dir, git := repository(t)
			git("config", "--global", "filter.fail.smudge", "false")
			for _, process := range []string{"notice-refused", "notice-told", action, "notice-known"} {
				if process == "notice-known" {
					forgetAdmissions(t, root)
				}
				run := exec.Command(os.Args[0], "-test.run=^$")
				run.Env = append(os.Environ(), restartRoot+"="+root, restartWhen+"="+process, noticeWorkspace+"="+dir)
				if out, err := run.CombinedOutput(); err != nil {
					t.Fatalf("%s: %v\n%s", process, err, out)
				}
			}
		})
	}
}

// removeMain is what the second process does first.
func removeMain(action string) rigOption {
	return func(r *turnRig) {
		if action != "notice-archive" && action != "notice-delete" {
			return
		}
		r.early = func(r *turnRig) {
			main := func() seam.OpaqueID {
				route, err := r.conversations.ReadAgentRoute(r.ctx, seam.StandingAgentID)
				if err != nil {
					r.t.Fatal(err)
				}
				return route.Target.ConversationID
			}
			if err := r.conversations.RestoreDurableInbox(r.ctx); err != nil { // the notice waits in memory, as it does while Gormlin runs
				r.t.Fatal(err)
			}
			remove, old := r.conversations.ArchiveConversation, main()
			if action == "notice-delete" {
				remove = r.conversations.DeleteConversation
			}
			if _, err := remove(r.ctx, seam.ConversationArchiveCommand{ConversationID: old, By: "operator"}); err != nil {
				r.t.Fatal(err)
			}
			if r.parent.ConversationID = main(); r.parent.ConversationID == old {
				r.t.Fatal("the agent has no new Main")
			}
		}
	}
}

// An agent that has no Main is nobody to tell: that is logged once and the
// finished run is left alone. It is told when it gets a Main.
func TestARunOfAnAgentWithoutAMainSettles(t *testing.T) {
	dir, git := repository(t)
	r := openTurnRig(t, filepath.Join(t.TempDir(), "data"), map[string][]reply{
		"outer": {{calls: []seam.ToolCall{call("dag", specOf("play"))}}, {calls: []seam.ToolCall{complete("Started it.")}}, {text: "Done."}},
		"play":  {{calls: []seam.ToolCall{complete("Built it.")}}, {text: "Done."}}}, inFolder(dir))
	r.configuration.SetStandingAgentEntries(helper{})
	r.failTheOffer(git, func() {})
	outer := r.submit(seam.DAGTaskSpec{Key: "outer", StandingAgentID: helperID})
	var id seam.OpaqueID
	r.until("the helper's run", func() bool {
		runs, _, err := r.store.ScanRuns(r.ctx, 0, 10)
		for _, run := range runs {
			if err == nil && run.RunID != outer {
				id = run.RunID
			}
		}
		return id != ""
	})
	r.until("the end of the run", func() bool {
		return r.run(id).State == "completed" && len(r.logged("DAG finished run settled", string(id))) == 1
	})
	passes := len(r.logged("unit_kind=dag.pass"))
	time.Sleep(4 * time.Second)
	refused, warned := r.logged("DAG hold inbox refused"), r.logged("level=WARN", "DAG hold inbox refused", "kind=review_offer_failed", "cause=agent_route_missing", "nobody to tell")
	if len(refused) != 1 || len(warned) != 1 || len(r.logged("DAG run still owes its parent a notice")) != 0 {
		t.Fatalf("refused %d times, warned %d times: %q %q", len(refused), len(warned), r.logged("DAG hold"), r.logged("standing route"))
	}
	if more := len(r.logged("unit_kind=dag.pass")) - passes; more > 2 {
		t.Fatalf("%d more passes over a finished run", more)
	}
	main := r.task(outer, "outer").Attempts[0].Child.ConversationID
	r.makeMain(helperID, main)
	r.until("the notice in the helper's Main", func() bool {
		return len(r.logged("DAG hold inbox enqueued", "kind=review_offer_failed", "conversation_id="+string(main))) == 1
	})
}
