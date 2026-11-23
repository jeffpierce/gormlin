package storagesweep

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const day = 24 * time.Hour

func TestThresholdsPerKindAndZeroMeansNever(t *testing.T) {
	e := newEnv(t)
	e.write("cmd", "command", jobfiles.StateDone, e.commandBody("cmd", nil, nil))
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.write("run", "dag", jobfiles.StateDone, dagDoc("", "completed"))
	e.write("goal1", "goal", jobfiles.StateCancelled, map[string]any{})
	e.writeRaw("replay", "dag_command", jobfiles.StateDone) // the store only creates these through the DAG owner

	e.advance(25 * time.Hour) // past the command threshold (24 h), short of the work threshold (7 d)
	r := e.sweep()
	if e.hot("cmd") || !e.archived("cmd") {
		t.Fatal("a command job finished 25 h ago was not archived")
	}
	for _, id := range []string{"kid", "run", "goal1", "replay"} {
		if !e.hot(id) {
			t.Fatalf("%s moved before the work-job threshold", id)
		}
	}
	if row := kindRow(t, r, "command"); row.Archived != 1 {
		t.Fatalf("command row: %+v", row)
	}

	e.advance(7 * day)
	r = e.sweep()
	for _, id := range []string{"kid", "run", "goal1"} {
		if !e.archived(id) {
			t.Fatalf("%s was not archived after 7 days", id)
		}
	}
	if !e.hot("replay") {
		t.Fatal("a DAG command record has no archive owner and must stay")
	}
	if row := kindRow(t, r, "dag_command"); skipped(row, skipKeptForReplay) != 1 {
		t.Fatalf("the replay record is not reported: %+v", row)
	}

	// 0 is never, for every archive threshold.
	e.settings.set(seam.StorageSettings{})
	e.write("cmd2", "command", jobfiles.StateDone, e.commandBody("cmd2", nil, nil))
	e.write("kid2", "child", jobfiles.StateDone, map[string]any{})
	e.advance(400 * day)
	r = e.sweep()
	if !e.hot("cmd2") || !e.hot("kid2") || r.Archived != 0 || r.Deleted != 0 {
		t.Fatalf("a threshold of 0 still moved or deleted something: %+v", r)
	}
	if r.Message != "Nothing was old enough to clean up." {
		t.Fatalf("message: %q", r.Message)
	}
}

func TestEveryNeverTouchCaseIsSkippedWithItsReason(t *testing.T) {
	e := newEnv(t)
	inLine := &seam.JobWaiter{State: seam.JobWaiterTerminal}
	transferred := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	e.write("running", "command", jobfiles.StateRunning, e.commandBody("running", nil, nil))
	e.write("held", "command", jobfiles.StateHeld, e.commandBody("held", nil, nil))
	e.write("interrupted", "command", jobfiles.StateInterrupted, e.commandBody("interrupted", nil, nil))
	e.write("queued", "command", jobfiles.StateDone, e.commandBody("queued", nil, nil))
	e.results.queued = []string{"queued"}
	e.write("owes", "command", jobfiles.StateDone, e.commandBody("owes", transferred, nil))
	e.write("heldresult", "command", jobfiles.StateDone, e.commandBody("heldresult", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultHeld}))
	e.write("pendingresult", "command", jobfiles.StateDone, e.commandBody("pendingresult", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultPending}))
	// These owe nothing: delivered in line, or the wake was enrolled in the parent's inbox.
	e.write("inline", "command", jobfiles.StateDone, e.commandBody("inline", inLine, nil))
	e.write("enrolled", "command", jobfiles.StateDone, e.commandBody("enrolled", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}))

	e.write("goalrun", "goal", jobfiles.StateRunning, map[string]any{})
	e.write("goalheld", "goal", jobfiles.StateHeld, map[string]any{})
	e.write("goalactive", "goal", jobfiles.StateRunning, map[string]any{})
	e.write("dagrun", "dag", jobfiles.StateRunning, dagDoc("", "running", "child-of-running"))
	e.write("dagheld", "dag", jobfiles.StateHeld, dagDoc("", "held"))
	e.write("dagheldtask", "dag", jobfiles.StateFailed, dagDoc("", "failed", "", "held"))
	e.write("daggoal", "dag", jobfiles.StateDone, dagDoc("goalactive", "completed"))
	e.write("child-of-running", "child", jobfiles.StateDone, map[string]any{})
	e.write("childrun", "child", jobfiles.StateRunning, map[string]any{})
	e.write("childint", "child", jobfiles.StateInterrupted, map[string]any{})
	e.write("childowes", "child", jobfiles.StateDone, map[string]any{})
	e.children.owed["childowes"] = "A retained child result is awaiting delivery."

	e.advance(30 * day)
	r := e.sweep()

	for _, id := range []string{"running", "held", "interrupted", "queued", "owes", "heldresult", "pendingresult", "goalrun", "goalheld", "goalactive", "dagrun", "dagheld",
		"dagheldtask", "daggoal", "child-of-running", "childrun", "childint", "childowes"} {
		if !e.hot(id) || e.archived(id) {
			t.Errorf("%s was touched but is on the never-touch list", id)
		}
	}
	for _, id := range []string{"inline", "enrolled"} {
		if !e.archived(id) {
			t.Errorf("%s owes nothing and should have been archived", id)
		}
	}
	cmd := kindRow(t, r, "command")
	for reason, want := range map[string]int{seam.StorageSkipRunning: 1, seam.StorageSkipHeld: 1, skipInterrupted: 1, seam.StorageSkipUndeliveredResult: 4} {
		if got := skipped(cmd, reason); got != want {
			t.Errorf("command skipped %s = %d, want %d (%+v)", reason, got, want, cmd.Skipped)
		}
	}
	if got := skipped(kindRow(t, r, "goal"), seam.StorageSkipGoalNotFinished); got != 3 {
		t.Errorf("goal not finished = %d", got)
	}
	dag := kindRow(t, r, "dag")
	if skipped(dag, seam.StorageSkipRunNotTerminal) != 1 || skipped(dag, seam.StorageSkipHeldTask) != 2 || skipped(dag, seam.StorageSkipActiveGoal) != 1 {
		t.Errorf("dag skips: %+v", dag.Skipped)
	}
	child := kindRow(t, r, "child")
	if skipped(child, seam.StorageSkipParentNotTerminal) != 1 || skipped(child, seam.StorageSkipRunning) != 1 || skipped(child, skipInterrupted) != 1 || skipped(child, seam.StorageSkipUndeliveredResult) != 1 {
		t.Errorf("child skips: %+v", child.Skipped)
	}
}

func TestDeleteOnlyAnArchivedCommandJobWhoseArchiveAgePassed(t *testing.T) {
	e := newEnv(t)
	e.write("old", "command", jobfiles.StateDone, e.commandBody("old", nil, nil))
	e.write("hothundred", "command", jobfiles.StateDone, e.commandBody("hothundred", nil, nil))
	e.advance(25 * time.Hour)
	e.sweep() // archives both and stamps them
	// A job the person archived by hand has no stamp: the clock starts when the sweep first sees it.
	e.write("byhand", "command", jobfiles.StateDone, e.commandBody("byhand", nil, nil))
	if err := e.jobs.Archive("byhand"); err != nil {
		t.Fatal(err)
	}
	// A hot job, however old, is never deleted: restore one and age it past the delete threshold.
	if err := e.jobs.Unarchive("hothundred"); err != nil {
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30}) // archive threshold 0: nothing is archived again

	e.advance(29 * day)
	r := e.sweep()
	if r.Deleted != 0 || !e.archived("old") || !e.archived("byhand") {
		t.Fatalf("deleted before the archive age passed: %+v", r)
	}
	e.advance(2 * day) // 31 days after 'old' was archived, 2 after 'byhand' was first seen
	r = e.sweep()
	if e.archived("old") || e.hot("old") {
		t.Fatal("an archived job past the delete age was not deleted")
	}
	if !e.archived("byhand") {
		t.Fatal("a job archived by hand was deleted before its own 30 days")
	}
	if !e.hot("hothundred") {
		t.Fatal("a job that is not archived was deleted")
	}
	if row := kindRow(t, r, "archived_command"); row.Deleted != 1 {
		t.Fatalf("archived_command row: %+v", row)
	}
	e.advance(29 * day)
	e.sweep()
	if e.archived("byhand") {
		t.Fatal("the by-hand archive was never deleted")
	}
	if !e.hot("hothundred") {
		t.Fatal("hot job deleted")
	}
	// 0 means never delete.
	e.write("kept", "command", jobfiles.StateDone, e.commandBody("kept", nil, nil))
	if err := e.jobs.Archive("kept"); err != nil {
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{})
	e.advance(3000 * day)
	e.sweep()
	e.sweep()
	if !e.archived("kept") {
		t.Fatal("a delete threshold of 0 deleted an archived job")
	}
}

func TestArchivedWorkJobsAreDeletedOnlyWhenAThresholdIsSet(t *testing.T) {
	e := newEnv(t)
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.advance(8 * day)
	e.sweep()
	if !e.archived("kid") {
		t.Fatal("child not archived")
	}
	e.advance(900 * day)
	e.sweep()
	if !e.archived("kid") {
		t.Fatal("archived work jobs are never deleted by default")
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedWorkJobsAfterDays: 10})
	e.sweep() // already past 10 days since it was archived
	if e.archived("kid") {
		t.Fatal("the work-job delete threshold was ignored")
	}
}

func TestOneFailingItemDoesNotStopThePass(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"a", "b", "c"} {
		e.write(id, "command", jobfiles.StateDone, e.commandBody(id, nil, nil))
	}
	e.life.fail["b"] = errBoom
	e.advance(25 * time.Hour)
	r := e.sweep()
	row := kindRow(t, r, "command")
	if row.Archived != 2 || row.Failed != 1 || r.Failed != 1 || !e.archived("a") || !e.archived("c") || !e.hot("b") {
		t.Fatalf("pass did not continue past the failure: %+v", row)
	}
	logs := e.logs.String()
	if !strings.Contains(logs, "level=WARN") || !strings.Contains(logs, "storage sweep: item not changed") || !strings.Contains(logs, "disk said no") || !strings.Contains(logs, "id=b") {
		t.Fatalf("no WARN with the cause:\n%s", logs)
	}
	if !strings.Contains(r.Message, "will be tried again next pass") {
		t.Fatalf("message: %q", r.Message)
	}
	// It is retried next pass, and the same refusal does not become a new WARN.
	e.logs.Reset()
	e.sweep()
	if strings.Contains(e.logs.String(), "level=WARN") {
		t.Fatalf("a repeated refusal logged another WARN:\n%s", e.logs.String())
	}
	delete(e.life.fail, "b")
	r = e.sweep()
	if !e.archived("b") || kindRow(t, r, "command").Archived != 1 {
		t.Fatalf("b was not retried: %+v", r)
	}
}

func TestFinishedLineAndRunNowReply(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	if r := e.sweep(); r.Message != "Nothing was old enough to clean up." || len(r.Kinds) != 0 || strings.Contains(e.logs.String(), "storage sweep finished") {
		t.Fatalf("a pass with nothing to do must be silent: %+v\n%s", r, e.logs.String())
	}
	e.advance(25 * time.Hour)
	r := e.sweep()
	if r.Archived != 1 || r.Deleted != 0 || r.Failed != 0 || r.BytesBefore == 0 || r.BytesBefore != r.BytesAfter || r.Message != "Archived 1 and deleted 0." {
		t.Fatalf("reply: %+v", r)
	}
	line := e.logs.String()
	for _, want := range []string{"msg=\"storage sweep finished\"", "kind=command", "archived=1", "deleted=0", "bytes_before=", "bytes_after=", "skipped_by_reason=", "elapsed_ms=", "trigger=run_now"} {
		if !strings.Contains(line, want) {
			t.Errorf("finished line lacks %s:\n%s", want, line)
		}
	}
}

func TestSettingsAreReadFreshEveryPass(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(25 * time.Hour)
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 48})
	if e.sweep(); e.archived("a") {
		t.Fatal("archived before the saved 48 hours")
	}
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 1})
	if e.sweep(); !e.archived("a") {
		t.Fatal("the changed threshold was not used on the next pass")
	}
}
