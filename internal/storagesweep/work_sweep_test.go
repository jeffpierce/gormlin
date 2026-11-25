package storagesweep

import (
	"context"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/conversation"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type fakeWork struct {
	holds      Holds
	childOwed  map[string]error
	holdsReads int
}

func (f *fakeWork) Holds(context.Context, bool) (Holds, error) {
	f.holdsReads++
	return f.holds, nil
}

func (f *fakeWork) ChildSettled(_ context.Context, job jobfiles.Job) error {
	return f.childOwed[job.ID]
}

func childBody(id, producerKind, resource string) map[string]any {
	return map[string]any{"admission": map[string]any{"work_origin_id": id, "producer": map[string]any{"kind": producerKind, "resource_id": resource}}}
}

// Finished child, DAG and goal jobs are archived once old enough; each one something still uses stays, with its reason.
func TestWorkJobsAreArchivedUnlessSomethingStillUsesThem(t *testing.T) {
	e := newEnv(t)
	e.work = &fakeWork{
		holds:     Holds{ActiveGoalChildren: map[string]string{"c-goal": "g-run"}, UnfinishedRuns: map[string]bool{"run-open": true}},
		childOwed: map[string]error{"c-owed": errors.New("result r1: no committed delivery to the parent found")},
	}
	e.build()
	e.write("c-old", "child", jobfiles.StateDone, childBody("c-old", "message", "op"))
	e.write("c-goal", "child", jobfiles.StateDone, childBody("c-goal", "message", "op"))
	e.write("c-run", "child", jobfiles.StateDone, childBody("c-run", seam.DAGRunWorkProducerKind, "run-open"))
	e.write("c-owed", "child", jobfiles.StateDone, childBody("c-owed", "message", "op"))
	e.write("c-busy", "child", jobfiles.StateRunning, childBody("c-busy", "message", "op"))
	e.write("g-done", "goal", jobfiles.StateDone, map[string]any{})
	e.write("g-stopped", "goal", jobfiles.StateCancelled, map[string]any{})
	e.write("g-live", "goal", jobfiles.StateRunning, map[string]any{})
	e.write("g-blocked", "goal", jobfiles.StateHeld, map[string]any{})
	e.write("d-done", "dag", jobfiles.StateFailed, map[string]any{})
	e.write("d-held", "dag", jobfiles.StateHeld, map[string]any{})
	e.write("d-live", "dag", jobfiles.StateRunning, map[string]any{})

	e.advance(6 * day)
	if r := e.sweep(); r.Archived != 0 {
		t.Fatalf("archived before the 7 day threshold: %+v", r)
	}
	e.advance(2 * day)
	r := e.sweep()
	for _, id := range []string{"c-old", "g-done", "g-stopped", "d-done"} {
		if !e.archived(id) || e.hot(id) {
			t.Errorf("%s is finished, old and unused, and was not archived", id)
		}
	}
	for _, id := range []string{"c-goal", "c-run", "c-owed", "c-busy", "g-live", "g-blocked", "d-held", "d-live"} {
		if !e.hot(id) || e.archived(id) {
			t.Errorf("%s is in use or unfinished and was archived", id)
		}
	}
	child, goal, run := kindRow(t, r, "child"), kindRow(t, r, "goal"), kindRow(t, r, "dag")
	if child.Archived != 1 || skipped(child, seam.StorageSkipActiveGoal) != 1 || skipped(child, seam.StorageSkipRunNotTerminal) != 1 ||
		skipped(child, seam.StorageSkipUndeliveredResult) != 1 || skipped(child, seam.StorageSkipRunning) != 1 {
		t.Errorf("child row: %+v", child)
	}
	if goal.Archived != 2 || skipped(goal, seam.StorageSkipGoalNotFinished) != 2 || run.Archived != 1 || skipped(run, seam.StorageSkipRunNotTerminal) != 2 {
		t.Errorf("goal row %+v, dag row %+v", goal, run)
	}
	if r.Archived != 4 {
		t.Errorf("reply: %+v", r)
	}
	log := e.logs.String()
	for _, want := range []string{"msg=\"storage sweep finished\"", "child=\"considered=5 archived=1", "goal=\"considered=4 archived=2", "dag=\"considered=3 archived=1"} {
		if !strings.Contains(log, want) {
			t.Errorf("receipt lacks %q:\n%s", want, log)
		}
	}
}

// dag_command records are never swept (they answer a repeat of a DAG command), while the child past its archive age is archived and then deleted.
func TestWorkPassOffAndDAGCommandRecordsStay(t *testing.T) {
	e := newEnv(t)
	e.work = &fakeWork{}
	e.build()
	e.write("c-old", "child", jobfiles.StateDone, childBody("c-old", "message", "op"))
	e.writeRaw("replay", "dag_command", jobfiles.StateDone)
	e.settings.set(seam.StorageSettings{ArchiveWorkJobsAfterDays: 1, DeleteArchivedWorkJobsAfterDays: 1})
	e.advance(400 * day)
	e.sweep()
	if !e.hot("replay") || e.archived("replay") || !e.archived("c-old") {
		t.Fatal("dag_command must stay hot, the child is archived")
	}
	e.advance(2 * day)
	if r := e.sweep(); !e.archived("c-old") && kindRow(t, r, "child").Deleted != 1 {
		t.Fatalf("archived child past its delete age was neither kept nor deleted: %+v", r)
	}
	if !e.hot("replay") {
		t.Fatal("dag_command was swept")
	}
}

// A child listed by a goal is archived (a goal reads archived children) but never deleted while the goal lists it.
func TestArchivedChildListedByAGoalIsNotDeleted(t *testing.T) {
	e := newEnv(t)
	work := &fakeWork{}
	e.work = work
	e.build()
	e.settings.set(seam.StorageSettings{ArchiveWorkJobsAfterDays: 1, DeleteArchivedWorkJobsAfterDays: 2})
	e.write("c-a", "child", jobfiles.StateDone, childBody("c-a", "message", "op"))
	e.write("c-b", "child", jobfiles.StateDone, childBody("c-b", "message", "op"))
	e.advance(2 * day)
	e.sweep() // both archived
	work.holds = Holds{AnyGoalChildren: map[string]string{"c-a": "g1"}}
	e.advance(3 * day)
	r := e.sweep()
	if !e.archived("c-a") || e.archived("c-b") || e.hot("c-b") {
		t.Fatalf("goal-listed child must stay, the other must go (reply %+v)\n%s", r, e.logs.String())
	}
	if row := kindRow(t, r, "child"); row.Deleted != 1 || skipped(row, seam.StorageSkipActiveGoal) != 1 {
		t.Fatalf("child row: %+v", row)
	}
}

type fakeTranscripts struct {
	candidates []conversation.ArchiveCandidate
	archiveErr map[string]error
	archived   []string
	rows       []conversation.ArchivedTranscript
	deleteErr  map[string]error
	deleted    []string
}

func (f *fakeTranscripts) ArchiveCandidates(context.Context, time.Time) ([]conversation.ArchiveCandidate, error) {
	return f.candidates, nil
}

func (f *fakeTranscripts) ArchiveForStorageSweep(_ context.Context, id seam.OpaqueID, _ time.Time) (conversation.StorageArchiveResult, error) {
	if err := f.archiveErr[string(id)]; err != nil {
		return conversation.StorageArchiveResult{}, err
	}
	f.archived = append(f.archived, string(id))
	return conversation.StorageArchiveResult{OriginalBytes: 1000, CompressedBytes: 100}, nil
}

func (f *fakeTranscripts) ArchivedTranscripts(context.Context) ([]conversation.ArchivedTranscript, error) {
	return f.rows, nil
}

func (f *fakeTranscripts) DeleteArchivedForStorageSweep(_ context.Context, id seam.OpaqueID, _ time.Time) (int64, error) {
	if err := f.deleteErr[string(id)]; err != nil {
		return 0, err
	}
	f.deleted = append(f.deleted, string(id))
	return 100, nil
}

func (f *fakeTranscripts) RemoveLeftoverArchiveSummaries(context.Context) (int, error) { return 0, nil }

func TestTranscriptsAreArchivedWhenIdleAndDeletedOnlyByTheirOwnSetting(t *testing.T) {
	e := newEnv(t)
	tr := &fakeTranscripts{
		candidates: []conversation.ArchiveCandidate{
			{ConversationID: "idle"},
			{ConversationID: "tab", OpenInTab: true},
			{ConversationID: "goal", ActiveGoal: true, QueuedInbox: true},
			{ConversationID: "late"},
			{ConversationID: "broken"},
			{ConversationID: "unchecked", CheckErr: errors.New("cannot read")},
		},
		archiveErr: map[string]error{
			"late":   &conversation.ArchiveBusyError{ConversationID: "late", Reasons: []string{"catalog_action_busy"}},
			"broken": errBoom,
		},
		rows: []conversation.ArchivedTranscript{
			{ConversationID: "old", ArchivedAt: e.now.Add(-60 * day)},
			{ConversationID: "new", ArchivedAt: e.now.Add(-2 * day)},
			{ConversationID: "plain"}, // archived before compression: no time
			{ConversationID: "busy", ArchivedAt: e.now.Add(-90 * day)},
		},
		deleteErr: map[string]error{"busy": conversation.ErrCatalogActionBusy},
	}
	e.tr = tr
	e.build()
	e.settings.set(seam.StorageSettings{ArchiveTranscriptsAfterDays: 7}) // delete setting 0: never
	r := e.sweep()
	row := kindRow(t, r, "transcript")
	if len(tr.archived) != 1 || tr.archived[0] != "idle" || row.Archived != 1 || row.Failed != 2 || len(tr.deleted) != 0 || row.Deleted != 0 {
		t.Fatalf("archived %v deleted %v row %+v", tr.archived, tr.deleted, row)
	}
	if skipped(row, "open_in_tab") != 1 || skipped(row, "queued_inbox") != 1 || skipped(row, "catalog_action_busy") != 1 || row.BytesBefore != 1000 || row.BytesAfter != 100 {
		t.Fatalf("transcript row: %+v", row)
	}

	e.settings.set(seam.StorageSettings{ArchiveTranscriptsAfterDays: 7, DeleteArchivedTranscriptsAfterDays: 30})
	e.logs.Reset()
	r = e.sweep()
	row = kindRow(t, r, "transcript")
	if len(tr.deleted) != 1 || tr.deleted[0] != "old" || row.Deleted != 1 || skipped(row, "catalog_action_busy") < 1 || r.Deleted != 1 {
		t.Fatalf("deleted %v row %+v reply %+v", tr.deleted, row, r)
	}
	log := e.logs.String()
	for _, want := range []string{"archived_age_unknown=1", "bytes_freed=100", "transcript=\"considered=", "deleted=1"} {
		if !strings.Contains(log, want) {
			t.Errorf("receipt lacks %q:\n%s", want, log)
		}
	}
}

// A pass that has nothing to do still leaves its receipt with every kind's row.
func TestAnEmptyPassStillWritesItsReceipt(t *testing.T) {
	e := newEnv(t)
	e.work, e.tr = &fakeWork{}, &fakeTranscripts{}
	e.build()
	e.sweep()
	log := e.logs.String()
	for _, want := range []string{"msg=\"storage sweep finished\"", "receipt=true", "command=\"considered=0", "child=\"considered=0", "dag=\"considered=0", "goal=\"considered=0", "transcript=\"considered=0", "bytes_freed=0"} {
		if !strings.Contains(log, want) {
			t.Errorf("empty-pass receipt lacks %q:\n%s", want, log)
		}
	}
}
