package storagesweep

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestDeleteOnlyAnArchivedCommandJobWhoseArchiveAgePassed(t *testing.T) {
	e := newEnv(t)
	e.write("old", "command", jobfiles.StateDone, e.commandBody("old", nil, nil))
	e.write("hothundred", "command", jobfiles.StateDone, e.commandBody("hothundred", nil, nil))
	e.advance(25 * time.Hour)
	e.sweep() // archives both; the lifecycle records the archive time of each
	if !e.stamped("old") {
		t.Fatal("archiving did not record when the job was archived")
	}
	e.advance(10 * day)
	e.write("byhand", "command", jobfiles.StateDone, e.commandBody("byhand", nil, nil))
	if err := e.life.Service.Archive("byhand", "operator"); err != nil { // a person archives one later: it carries its own time
		t.Fatal(err)
	}
	if err := e.life.Service.Unarchive("hothundred", "operator"); err != nil { // a hot job is never deleted, however old
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30}) // archive thresholds 0: nothing is archived again

	e.advance(19 * day) // 29 days after 'old' was archived
	if r := e.sweep(); r.Deleted != 0 || !e.archived("old") || !e.archived("byhand") {
		t.Fatalf("deleted before the archive age passed: %+v", r)
	}
	e.advance(2 * day) // 31 days after 'old', 21 after 'byhand'
	r := e.sweep()
	if e.archived("old") || e.hot("old") || e.stamped("old") {
		t.Fatal("an archived job past the delete age was not deleted with its archive time")
	}
	if !e.archived("byhand") {
		t.Fatal("a job a person archived later was deleted before its own 30 days")
	}
	if !e.hot("hothundred") {
		t.Fatal("a job that is not archived was deleted")
	}
	if row := kindRow(t, r, "archived_command"); row.Deleted != 1 {
		t.Fatalf("archived_command row: %+v", row)
	}
	e.advance(10 * day)
	if e.sweep(); e.archived("byhand") {
		t.Fatal("the by-hand archive was never deleted")
	}
	// 0 means never delete.
	e.write("kept", "command", jobfiles.StateDone, e.commandBody("kept", nil, nil))
	if err := e.life.Service.Archive("kept", "operator"); err != nil {
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{})
	e.advance(3000 * day)
	e.sweep()
	if !e.archived("kept") {
		t.Fatal("a delete threshold of 0 deleted an archived job")
	}
}

func TestAnArchiveWithNoRecordedTimeIsNeverDeletedByAge(t *testing.T) {
	e := newEnv(t)
	e.write("legacy", "command", jobfiles.StateDone, e.commandBody("legacy", nil, nil))
	if err := e.life.Service.Archive("legacy", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := os.Remove(filepath.Join(e.root, "jobs", "archive", "legacy"+jobfiles.ArchiveStampExt)); err != nil { // archived before archive times were recorded
		t.Fatal(err)
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30})
	e.advance(400 * day)
	r := e.sweep()
	if !e.archived("legacy") || r.Deleted != 0 || skipped(kindRow(t, r, "archived_command"), skipArchiveAgeUnknown) != 1 {
		t.Fatalf("a job with no archive time was deleted or not reported: %+v", r)
	}
	// Archiving it again (what a person does to start its clock) records a time; 30 days later it goes.
	if err := e.life.Service.Unarchive("legacy", "operator"); err != nil {
		t.Fatal(err)
	}
	if err := e.life.Service.Archive("legacy", "operator"); err != nil {
		t.Fatal(err)
	}
	e.advance(29 * day)
	if e.sweep(); !e.archived("legacy") {
		t.Fatal("deleted before its new archive time reached 30 days")
	}
	e.advance(2 * day)
	if e.sweep(); e.archived("legacy") {
		t.Fatal("not deleted 31 days after its new archive time")
	}
}

// A person restores the job after the sweep chose it and before the lifecycle deletes it. The delete decides under the
// lock that places the job, finds it active, and removes nothing.
func TestRestoreRightBeforeTheDeleteLosesNothing(t *testing.T) {
	e := newEnv(t)
	e.write("a", "command", jobfiles.StateDone, e.commandBody("a", nil, nil))
	e.advance(25 * time.Hour)
	e.sweep()
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30})
	e.advance(31 * day)
	e.life.beforeDelete = func(id string) {
		if err := e.life.Service.Unarchive(id, "operator"); err != nil {
			t.Error(err)
		}
	}
	r := e.sweep()
	if !e.hot("a") || e.archived("a") || r.Deleted != 0 || skipped(kindRow(t, r, "archived_command"), skipRestored) != 1 {
		t.Fatalf("a job restored between the sweep's look and the delete was removed or miscounted: hot=%v %+v", e.hot("a"), r)
	}
}

// The inline-settled job owes nothing: it archives, and the production fence lets its deletion through. One whose
// wake was handed to its parent is refused by that same fence (nothing here can pin the parent transcript), and is counted as
// a failure with its cause rather than being removed.
func TestCommandDeleteUsesTheProductionRuleForResults(t *testing.T) {
	e := newEnv(t)
	inLine := &seam.JobWaiter{State: seam.JobWaiterTerminal}
	handed := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	e.write("inline", "command", jobfiles.StateDone, e.commandBody("inline", inLine, nil))
	e.write("handed", "command", jobfiles.StateDone, e.commandBody("handed", handed, &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}))
	e.committed.set(true, nil) // the parent transcript holds the earlier run's item, so the sweep archives it
	e.advance(25 * time.Hour)
	e.sweep()
	if !e.archived("inline") || !e.archived("handed") {
		t.Fatal("both owe nothing and should be archived")
	}
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30})
	e.advance(31 * day)
	r := e.sweep()
	row := kindRow(t, r, "archived_command")
	if e.archived("inline") || !e.archived("handed") || row.Deleted != 1 || row.Failed != 1 {
		t.Fatalf("inline archived=%v handed archived=%v: %+v", e.archived("inline"), e.archived("handed"), row)
	}
}

func TestArchivedWorkJobsAreDeletedOnlyWhenAThresholdIsSetAndGuardsSeeAnUnattendedDelete(t *testing.T) {
	e := newEnv(t)
	sawUnattended := false
	if err := e.life.Service.RegisterDeleteGuard("child", func(ctx context.Context, job jobfiles.Job) error {
		sawUnattended = jobfiles.UnattendedDelete(ctx)
		if sawUnattended && e.children.owed[job.ID] != "" {
			return errors.New("the child's result is still owed to its parent")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.write("owing", "child", jobfiles.StateDone, map[string]any{})
	e.advance(8 * day)
	e.sweep()
	if !e.archived("kid") || !e.archived("owing") {
		t.Fatal("children not archived")
	}
	e.children.owed["owing"] = "" // the archive step asked the delivery review while it was empty
	e.advance(900 * day)
	e.sweep()
	if !e.archived("kid") {
		t.Fatal("archived work jobs are never deleted by default")
	}
	e.children.owed["owing"] = "A retained child result is awaiting delivery."
	e.settings.set(seam.StorageSettings{DeleteArchivedWorkJobsAfterDays: 10})
	r := e.sweep()
	if e.archived("kid") || !e.archived("owing") || !sawUnattended {
		t.Fatalf("kid archived=%v owing archived=%v unattended seen=%v: %+v", e.archived("kid"), e.archived("owing"), sawUnattended, r)
	}
	if row := kindRow(t, r, "child"); row.Deleted != 1 || row.Failed != 1 {
		t.Fatalf("child row: %+v", row)
	}
}

// What each deletion would scan the whole retained inventory for is read once per batch, not once per job.
func TestDeleteContextIsReadOncePerBatch(t *testing.T) {
	e := newEnv(t)
	for _, id := range []string{"a", "b", "c", "d", "e"} {
		e.write(id, "command", jobfiles.StateDone, e.commandBody(id, nil, nil))
	}
	e.advance(25 * time.Hour)
	e.sweep()
	e.settings.set(seam.StorageSettings{DeleteArchivedCommandJobsAfterDays: 30})
	e.advance(31 * day)
	if r := e.sweep(); r.Deleted != 5 || e.prepared != 1 {
		t.Fatalf("deleted %d with %d reads of the delete context, want 5 and 1", r.Deleted, e.prepared)
	}
}
