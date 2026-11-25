package storagesweep

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const day = 24 * time.Hour

// With no owner access composed for work jobs, only finished command jobs are archived; every other kind stays where
// it is however old it is. An archived command job is deleted once its archive time is older than the delete setting.
func TestWithoutWorkOwnersOnlyCommandJobsAreSwept(t *testing.T) {
	e := newEnv(t)
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 1, ArchiveTranscriptsAfterDays: 1,
		DeleteArchivedCommandJobsAfterDays: 1, DeleteArchivedWorkJobsAfterDays: 1, DeleteArchivedTranscriptsAfterDays: 1})
	e.write("cmd", "command", jobfiles.StateDone, e.commandBody("cmd", nil, nil))
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.write("run", "dag", jobfiles.StateDone, map[string]any{"run_id": "run", "state": "completed"})
	e.write("goal1", "goal", jobfiles.StateCancelled, map[string]any{})
	e.writeRaw("replay", "dag_command", jobfiles.StateDone) // the store only creates these through the DAG owner

	e.advance(400 * day)
	r := e.sweep()
	if e.hot("cmd") || !e.archived("cmd") {
		t.Fatal("a command job finished 400 days ago was not archived")
	}
	for _, id := range []string{"kid", "run", "goal1", "replay"} {
		if !e.hot(id) || e.archived(id) {
			t.Fatalf("%s is not a command job and must not be touched", id)
		}
	}
	if len(r.Kinds) != 1 || r.Kinds[0].Kind != "command" || r.Archived != 1 || r.Deleted != 0 {
		t.Fatalf("reply: %+v", r)
	}
	// Another pass a year later: the archived command job is deleted (archived over 1 day ago), nothing else moved.
	e.advance(400 * day)
	r = e.sweep()
	if e.archived("cmd") || e.hot("cmd") || e.life.calls("archive ") != 1 || kindRow(t, r, "command").Deleted != 1 || r.Deleted != 1 {
		t.Fatalf("the archived job was not deleted, or something was archived again (calls: %v, reply %+v)\n%s", e.life.log, r, e.logs.String())
	}
	for _, id := range []string{"kid", "run", "goal1", "replay"} {
		if !e.hot(id) || e.archived(id) {
			t.Fatalf("%s was touched with no work owner composed", id)
		}
	}
}

func TestThresholdInHoursAndZeroMeansNever(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(23 * time.Hour)
	if e.sweep(); e.archived("a") {
		t.Fatal("archived before the 24 hour threshold")
	}
	e.advance(2 * time.Hour)
	r := e.sweep()
	if !e.archived("a") || kindRow(t, r, "command").Archived != 1 {
		t.Fatalf("not archived after 25 hours: %+v", r)
	}

	e.settings.set(seam.StorageSettings{}) // 0 is never
	e.write("b", "command", jobfiles.StateDone, e.commandBody("b", nil, nil))
	e.advance(400 * day)
	r = e.sweep()
	if !e.hot("b") || r.Archived != 0 || r.Message != "Nothing was old enough to clean up." {
		t.Fatalf("a threshold of 0 still moved something: %+v", r)
	}
}

func TestEveryNeverTouchCaseIsSkippedWithItsReason(t *testing.T) {
	e := newEnv(t)
	inLine := &seam.JobWaiter{State: seam.JobWaiterTerminal}
	transferred := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	e.write("running", "command", jobfiles.StateRunning, e.commandBody("running", nil, nil))
	e.write("held", "command", jobfiles.StateHeld, e.commandBody("held", nil, nil))
	e.write("interrupted", "command", jobfiles.StateInterrupted, e.commandBody("interrupted", nil, nil))
	// An enrolled wake still excludes the job, regardless of its delivery history.
	e.write("enrolledearlier", "command", jobfiles.StateDone, e.commandBody("enrolledearlier", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}))

	e.write("owes", "command", jobfiles.StateDone, e.commandBody("owes", transferred, nil))
	e.write("heldresult", "command", jobfiles.StateDone, e.commandBody("heldresult", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultHeld}))
	e.write("pendingresult", "command", jobfiles.StateDone, e.commandBody("pendingresult", nil, &seam.JobResultOutboxRecord{State: seam.JobResultPending}))
	e.write("attached", "command", jobfiles.StateDone, e.commandBody("attached", &seam.JobWaiter{State: seam.JobWaiterAttached}, nil))
	// This owes nothing: the caller received the result in line.
	e.write("inline", "command", jobfiles.StateDone, e.commandBody("inline", inLine, nil))

	e.advance(30 * day)
	r := e.sweep()

	for _, id := range []string{"running", "held", "interrupted", "enrolledearlier", "owes", "heldresult", "pendingresult"} {
		if !e.hot(id) || e.archived(id) {
			t.Errorf("%s was touched but is on the never-touch list", id)
		}
	}
	if !e.archived("inline") || !e.archived("attached") {
		t.Error("a job whose caller received the result in line owes nothing and should have been archived")
	}
	cmd := kindRow(t, r, "command")
	for reason, want := range map[string]int{seam.StorageSkipRunning: 1, seam.StorageSkipHeld: 1, skipInterrupted: 1, "detached_result": 4} {
		if got := skipped(cmd, reason); got != want {
			t.Errorf("command skipped %s = %d, want %d (%+v)", reason, got, want, cmd.Skipped)
		}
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
	if r := e.sweep(); skipped(kindRow(t, r, "command"), "too_young") != 1 || strings.Count(e.logs.String(), "storage sweep finished") != 1 {
		t.Fatalf("expected one receipt counting the young job: %+v\n%s", r, e.logs.String())
	}
	e.advance(25 * time.Hour)
	r := e.sweep()
	if r.Archived != 1 || r.Deleted != 0 || r.Failed != 0 || r.BytesBefore == 0 || r.BytesBefore != r.BytesAfter || r.Message != "Archived 1." {
		t.Fatalf("reply: %+v", r)
	}
	line := e.logs.String()
	for _, want := range []string{"msg=\"storage sweep finished\"", "considered=1", "archived=1", "failed=0", "bytes_before=", "bytes_after=", "skipped_by_reason=", "elapsed_ms=", "trigger=run_now"} {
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
