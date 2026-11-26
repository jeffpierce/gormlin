package storagesweep

import (
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

const day = 24 * time.Hour

// gone says the job has no envelope left, hot or archived.
func (e *env) gone(id string) bool { return !e.hot(id) && !e.archived(id) }

// With no owner access composed for work jobs, only finished command jobs are swept, and they are deleted, never
// archived (gormlin:199); every other kind stays where it is however old it is.
func TestWithoutWorkOwnersOnlyCommandJobsAreSwept(t *testing.T) {
	e := newEnv(t)
	e.settings.set(seam.StorageSettings{DeleteCommandJobsAfterHours: 24, ArchiveWorkJobsAfterDays: 1, ArchiveTranscriptsAfterDays: 1,
		DeleteArchivedWorkJobsAfterDays: 1, DeleteArchivedTranscriptsAfterDays: 1})
	e.write("cmd", "command", jobfiles.StateDone, e.commandBody("cmd", nil, nil))
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.write("run", "dag", jobfiles.StateDone, map[string]any{"run_id": "run", "state": "completed"})
	e.write("goal1", "goal", jobfiles.StateCancelled, map[string]any{})
	e.writeRaw("replay", "dag_command", jobfiles.StateDone) // the store only creates these through the DAG owner

	e.advance(400 * day)
	r := e.sweep()
	if !e.gone("cmd") || e.life.calls("archive ") != 0 {
		t.Fatalf("a command job finished 400 days ago was not deleted (calls %v)", e.life.log)
	}
	for _, id := range []string{"kid", "run", "goal1", "replay"} {
		if !e.hot(id) || e.archived(id) {
			t.Fatalf("%s is not a command job and must not be touched", id)
		}
	}
	if len(r.Kinds) != 1 || r.Kinds[0].Kind != "command" || r.Archived != 0 || r.Deleted != 1 || r.Message != "Deleted 1." {
		t.Fatalf("reply: %+v", r)
	}
}

// The command jobs earlier versions archived are deleted by the same pass, through the same checks.
func TestArchivedCommandJobsAreDeleted(t *testing.T) {
	e := newEnv(t)
	transferred := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	for _, id := range []string{"old-a", "old-b", "old-c"} {
		e.write(id, "command", jobfiles.StateDone, e.commandBody(id, nil, nil))
	}
	e.write("old-owes", "command", jobfiles.StateDone, e.commandBody("old-owes", transferred, nil))
	for _, id := range []string{"old-a", "old-b", "old-c"} {
		if err := e.life.Service.Archive(id, "person"); err != nil {
			t.Fatal(err)
		}
	}
	if err := e.jobs.Archive("old-owes"); err != nil { // the manual archive refuses an owed result; put it there as a file move
		t.Fatal(err)
	}
	e.advance(2 * day)
	r := e.sweep()
	for _, id := range []string{"old-a", "old-b", "old-c"} {
		if !e.gone(id) {
			t.Errorf("archived command job %s was not deleted", id)
		}
	}
	if !e.archived("old-owes") {
		t.Fatal("an archived command job whose result is still owed was deleted")
	}
	row := kindRow(t, r, "command")
	if row.Deleted != 3 || skipped(row, seam.StorageSkipUndeliveredResult) != 1 || row.Archived != 0 {
		t.Fatalf("command row: %+v", row)
	}
	log := e.logs.String()
	for _, want := range []string{`msg="storage sweep: finished commands deleted"`, "receipt=true", "listed_archived=4", "deleted=3", "kept_undelivered=1",
		"kept_running=0", "kept_resources=0", "failed=0", "elapsed_ms="} {
		if !strings.Contains(log, want) {
			t.Errorf("command receipt lacks %q:\n%s", want, log)
		}
	}
}

func TestThresholdInHoursAndZeroMeansNever(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(23 * time.Hour)
	if e.sweep(); !e.hot("a") {
		t.Fatal("deleted before the 24 hour threshold")
	}
	e.advance(2 * time.Hour)
	r := e.sweep()
	if !e.gone("a") || kindRow(t, r, "command").Deleted != 1 {
		t.Fatalf("not deleted after 25 hours: %+v", r)
	}

	e.settings.set(seam.StorageSettings{}) // 0 is never
	e.write("b", "command", jobfiles.StateDone, e.commandBody("b", nil, nil))
	e.advance(400 * day)
	r = e.sweep()
	if !e.hot("b") || r.Deleted != 0 || r.Message != "Nothing was old enough to clean up." {
		t.Fatalf("a threshold of 0 still deleted something: %+v", r)
	}
}

// Every command job the delete must keep stays, counted under its reason; the rest are deleted.
func TestEveryKeptCommandIsSkippedWithItsReason(t *testing.T) {
	e := newEnv(t)
	inLine := &seam.JobWaiter{State: seam.JobWaiterTerminal}
	transferred := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	e.write("running", "command", jobfiles.StateRunning, e.commandBody("running", nil, nil))
	e.write("held", "command", jobfiles.StateHeld, e.commandBody("held", nil, nil))
	// Results that cannot be shown to have reached their conversation.
	e.write("enrolledearlier", "command", jobfiles.StateDone, e.commandBody("enrolledearlier", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}))
	e.write("owes", "command", jobfiles.StateDone, e.commandBody("owes", transferred, nil))
	e.write("heldresult", "command", jobfiles.StateDone, e.commandBody("heldresult", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultHeld}))
	e.write("pendingresult", "command", jobfiles.StateDone, e.commandBody("pendingresult", nil, &seam.JobResultOutboxRecord{State: seam.JobResultPending}))
	// An operator resolved it while its processes may still exist.
	resources := e.commandBody("resources", nil, nil)
	record := resources["record"].(seam.JobRecord)
	record.ResourceResolution = &seam.JobResourceResolution{Disposition: seam.JobResolutionKeepResources}
	resources["record"] = record
	e.write("resources", "command", jobfiles.StateInterrupted, resources)
	// These owe nothing: the caller received the result in line, or is still attached to a finished job.
	e.write("inline", "command", jobfiles.StateDone, e.commandBody("inline", inLine, nil))
	e.write("attached", "command", jobfiles.StateDone, e.commandBody("attached", &seam.JobWaiter{State: seam.JobWaiterAttached}, nil))
	e.write("interrupted", "command", jobfiles.StateInterrupted, e.commandBody("interrupted", nil, nil)) // a command is never resumed

	e.advance(30 * day)
	r := e.sweep()

	for _, id := range []string{"running", "held", "enrolledearlier", "owes", "heldresult", "pendingresult", "resources"} {
		if !e.hot(id) {
			t.Errorf("%s was deleted but must be kept", id)
		}
	}
	for _, id := range []string{"inline", "attached", "interrupted"} {
		if !e.gone(id) {
			t.Errorf("%s owes nothing and should have been deleted", id)
		}
	}
	cmd := kindRow(t, r, "command")
	for reason, want := range map[string]int{seam.StorageSkipRunning: 1, seam.StorageSkipHeld: 1, seam.StorageSkipUndeliveredResult: 4, seam.StorageSkipResourcesRetained: 1} {
		if got := skipped(cmd, reason); got != want {
			t.Errorf("command skipped %s = %d, want %d (%+v)", reason, got, want, cmd.Skipped)
		}
	}
	if cmd.Deleted != 3 || cmd.Failed != 0 {
		t.Errorf("command row: %+v", cmd)
	}
	log := e.logs.String()
	for _, want := range []string{"deleted=3", "kept_running=2", "kept_undelivered=4", "kept_resources=1", "failed=0"} {
		if !strings.Contains(log, want) {
			t.Errorf("command receipt lacks %q:\n%s", want, log)
		}
	}
}

// A command job a goal that is still going lists as its work stays.
func TestCommandListedByAnActiveGoalIsKept(t *testing.T) {
	e := newEnv(t)
	e.work = &fakeWork{holds: Holds{ActiveGoalChildren: map[string]string{"goalwork": "g1"}}}
	e.build()
	e.write("goalwork", "command", jobfiles.StateDone, e.commandBody("goalwork", nil, nil))
	e.write("plain", "command", jobfiles.StateDone, e.commandBody("plain", nil, nil))
	e.advance(2 * day)
	r := e.sweep()
	if !e.hot("goalwork") || !e.gone("plain") || skipped(kindRow(t, r, "command"), seam.StorageSkipActiveGoal) != 1 {
		t.Fatalf("goal work must stay, the other must go: %+v", kindRow(t, r, "command"))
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
	if row.Deleted != 2 || row.Failed != 1 || r.Failed != 1 || !e.gone("a") || !e.gone("c") || !e.hot("b") {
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
	if !e.gone("b") || kindRow(t, r, "command").Deleted != 1 {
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
	if r.Archived != 0 || r.Deleted != 1 || r.Failed != 0 || r.BytesBefore == 0 || r.BytesAfter != 0 || r.Message != "Deleted 1." {
		t.Fatalf("reply: %+v", r)
	}
	line := e.logs.String()
	for _, want := range []string{"msg=\"storage sweep finished\"", "considered=1", "deleted=1", "failed=0", "bytes_before=", "bytes_freed=", "skipped_by_reason=", "elapsed_ms=", "trigger=run_now"} {
		if !strings.Contains(line, want) {
			t.Errorf("finished line lacks %s:\n%s", want, line)
		}
	}
}

func TestSettingsAreReadFreshEveryPass(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(25 * time.Hour)
	e.settings.set(seam.StorageSettings{DeleteCommandJobsAfterHours: 48})
	if e.sweep(); !e.hot("a") {
		t.Fatal("deleted before the saved 48 hours")
	}
	e.settings.set(seam.StorageSettings{DeleteCommandJobsAfterHours: 1})
	if e.sweep(); !e.gone("a") {
		t.Fatal("the changed threshold was not used on the next pass")
	}
}
