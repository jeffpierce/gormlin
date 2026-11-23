package storagesweep

import (
	"context"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// stalePicks is the hot job index as the pass reads it, with a person's (or the app's) write landing right after
// the listing: what the pass listed is then older than the file.
type stalePicks struct {
	Jobs
	after func(kind string)
}

func (s stalePicks) ListEnvelopes(kind string) ([]jobfiles.Job, error) {
	listed, err := s.Jobs.ListEnvelopes(kind)
	if s.after != nil {
		s.after(kind)
	}
	return listed, err
}

func (e *env) withJobs(j Jobs) {
	e.t.Helper()
	sw, err := New(Config{Context: context.Background(), Jobs: j, Files: e.homes.Files, Lifecycle: e.life, Owed: e.cmd, Children: e.children, Transcripts: e.ts, Settings: e.settings,
		Log: e.sw.cfg.Log, Now: func() time.Time { return e.now }})
	if err != nil {
		e.t.Fatal(err)
	}
	e.sw = sw
}

// A DAG run is reopened (a retry) after the pass listed it as finished: the file is read again right before the
// move, so the run, and a child it now holds, stay where they are.
func TestAJobWrittenAfterTheListingIsReadAgainAndLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write("run", "dag", jobfiles.StateDone, dagDoc("", "completed"))
	e.write("run2", "dag", jobfiles.StateDone, dagDoc("", "completed"))
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	e.write("later", "command", jobfiles.StateDone, e.commandBody("later", nil, nil))
	e.advance(30 * day)
	e.withJobs(stalePicks{Jobs: e.jobs, after: func(kind string) {
		switch kind {
		case "command":
			e.write("later", "command", jobfiles.StateRunning, e.commandBody("later", nil, nil)) // started again after it was listed as finished
		case "child":
			e.write("run", "dag", jobfiles.StateRunning, dagDoc("", "running", "kid")) // reopened, and it holds the child
		case "dag":
			e.write("run2", "dag", jobfiles.StateRunning, dagDoc("", "running")) // reopened after it was listed as finished
		}
	}})
	r := e.sweep()
	if got := skipped(kindRow(t, r, "command"), seam.StorageSkipRunning); got != 1 {
		t.Fatalf("a command job started again after the listing was not left alone: %+v", kindRow(t, r, "command"))
	}
	if !e.hot("run") || !e.hot("run2") || !e.hot("kid") || !e.hot("later") {
		t.Fatalf("a job written after the listing was moved: run hot=%v run2 hot=%v kid hot=%v later hot=%v", e.hot("run"), e.hot("run2"), e.hot("kid"), e.hot("later"))
	}
	if got := skipped(kindRow(t, r, "child"), seam.StorageSkipParentNotTerminal); got != 1 {
		t.Fatalf("the child held by the reopened run was not counted as held: %+v", kindRow(t, r, "child"))
	}
}

// A DAG run file that cannot be read could be the run that holds a child: no child is archived while any is unreadable.
func TestAnUnreadableRunBlocksArchivingChildren(t *testing.T) {
	e := newEnv(t)
	e.write("kid", "child", jobfiles.StateDone, map[string]any{})
	if err := os.WriteFile(filepath.Join(e.root, "jobs", "broken.json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	e.advance(30 * day)
	r := e.sweep()
	row := kindRow(t, r, "child")
	if !e.hot("kid") || row.Archived != 0 || row.Failed != 1 || !strings.Contains(e.logs.String(), "cannot be read") {
		t.Fatalf("a child was archived while a run file was unreadable: %+v\n%s", row, e.logs.String())
	}
}

func TestAFinishedRunOfAnActiveGoalStaysAndOneOfAStoppedGoalGoes(t *testing.T) {
	e := newEnv(t)
	e.write("activegoal", "goal", jobfiles.StateRunning, map[string]any{})
	e.write("stoppedgoal", "goal", jobfiles.StateCancelled, map[string]any{})
	e.write("a", "dag", jobfiles.StateDone, dagDoc("activegoal", "completed"))
	e.write("b", "dag", jobfiles.StateDone, dagDoc("stoppedgoal", "completed"))
	e.write("c", "dag", jobfiles.StateDone, dagDoc("", "interrupted")) // the body says it is not at rest even though the envelope says done
	e.advance(30 * day)
	r := e.sweep()
	dag := kindRow(t, r, "dag")
	if !e.hot("a") || !e.archived("b") || !e.hot("c") || skipped(dag, seam.StorageSkipActiveGoal) != 1 || skipped(dag, seam.StorageSkipRunNotTerminal) != 1 {
		t.Fatalf("dag row: %+v", dag)
	}
}

// The job file moved but its owner could not drop its copy: the job leaves the hot list, so only a memory of it makes the next
// pass finish the archive (a repeat of Archive finishes what is left).
func TestAnArchiveLeftHalfDoneIsFinishedByTheNextPass(t *testing.T) {
	e := newEnv(t)
	e.child.fails = 1
	e.write("half", "child", jobfiles.StateDone, map[string]any{})
	e.advance(8 * day)
	r := e.sweep()
	if row := kindRow(t, r, "child"); row.Archived != 0 || row.Failed != 1 || !e.archived("half") {
		t.Fatalf("first pass: %+v archived=%v", row, e.archived("half"))
	}
	if len(e.sw.unfinished) != 1 {
		t.Fatalf("the half-done archive was not remembered: %v", e.sw.unfinished)
	}
	e.logs.Reset()
	r = e.sweep()
	if len(e.sw.unfinished) != 0 || kindRow(t, r, "child").Failed != 0 || !strings.Contains(e.logs.String(), "finished an archive an earlier pass left half done") {
		t.Fatalf("the next pass did not finish it: unfinished=%v %+v\n%s", e.sw.unfinished, r, e.logs.String())
	}
}

func TestLeftoverTempFilesInTheArchiveFoldersAreRemovedAfterADay(t *testing.T) {
	e := newEnv(t)
	put := func(rel string, age time.Duration) string {
		path := filepath.Join(e.root, filepath.FromSlash(rel))
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte("x"), 0o600); err != nil {
			t.Fatal(err)
		}
		when := e.now.Add(-age)
		if err := os.Chtimes(path, when, when); err != nil {
			t.Fatal(err)
		}
		return path
	}
	old1 := put("jobs/archive/.job.json.123.tmp", 48*time.Hour)
	old2 := put("transcripts/archive/.gen-aa.jsonl.gz.9.tmp", 48*time.Hour)
	old3 := put("transcripts/archive/expanded/.gen-aa.jsonl.5.tmp", 48*time.Hour)
	fresh := put("transcripts/archive/.gen-bb.jsonl.gz.7.tmp", time.Hour)
	plain := put("jobs/archive/real.json", 48*time.Hour)
	hot := put("jobs/.job.json.1.tmp", 48*time.Hour) // not an archive folder: not this cleanup's business
	e.sweep()
	for _, gone := range []string{old1, old2, old3} {
		if exists(gone) {
			t.Errorf("%s is a day-old leftover and should be removed", gone)
		}
	}
	for _, kept := range []string{fresh, plain, hot} {
		if !exists(kept) {
			t.Errorf("%s must be kept", kept)
		}
	}
	if !strings.Contains(e.logs.String(), "storage sweep removed leftover temporary files") || !strings.Contains(e.logs.String(), "removed=3") {
		t.Fatalf("no INFO with the count:\n%s", e.logs.String())
	}
}
