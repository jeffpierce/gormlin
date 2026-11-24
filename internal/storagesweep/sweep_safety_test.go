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

// staleList is the hot job index as the pass reads it, with a write landing right after the listing: what the
// pass listed is then older than the file.
type staleList struct {
	Jobs
	after func(kind string)
}

func (s staleList) ListEnvelopes(kind string) ([]jobfiles.Job, error) {
	listed, err := s.Jobs.ListEnvelopes(kind)
	if s.after != nil {
		s.after(kind)
	}
	return listed, err
}

// A command job is started again after the pass listed it as finished: the file is read again right before the
// move, so it stays where it is.
func TestAJobWrittenAfterTheListingIsReadAgainAndLeftAlone(t *testing.T) {
	e := newEnv(t)
	e.write("later", "command", jobfiles.StateDone, e.commandBody("later", nil, nil))
	e.advance(30 * day)
	sw, err := New(Config{Context: context.Background(), Jobs: staleList{Jobs: e.jobs, after: func(string) {
		e.write("later", "command", jobfiles.StateRunning, e.commandBody("later", nil, nil))
	}}, Files: e.homes.Files, Lifecycle: e.life, Owed: e.cmd, Settings: e.settings, Log: e.sw.cfg.Log, Now: func() time.Time { return e.now }})
	if err != nil {
		t.Fatal(err)
	}
	e.sw = sw
	r := e.sweep()
	if got := skipped(kindRow(t, r, "command"), seam.StorageSkipRunning); got != 1 || !e.hot("later") {
		t.Fatalf("a command job started again after the listing was not left alone: %+v hot=%v", kindRow(t, r, "command"), e.hot("later"))
	}
}

// halfDone leaves a command job in the state a failed drop leaves it in: the envelope is in the archive and the
// sweep remembers it.
func (e *env) halfDone(id string) {
	e.t.Helper()
	e.command.fails = 1
	e.write(id, "command", jobfiles.StateDone, e.commandBody(id, nil, nil))
	e.advance(25 * time.Hour)
	r := e.sweep()
	if row := kindRow(e.t, r, "command"); row.Archived != 0 || row.Failed != 1 || !e.archived(id) {
		e.t.Fatalf("setup: the first pass should leave %s half done: %+v archived=%v", id, row, e.archived(id))
	}
	if _, ok := e.sw.unfinished[id]; !ok {
		e.t.Fatalf("setup: the half-done archive was not remembered: %v", e.sw.unfinished)
	}
}

// The job file moved but its owner could not drop its copy: the job leaves the hot list, so only a memory of it makes
// the next pass finish the archive (a repeat of the archive finishes what is left).
func TestAnArchiveLeftHalfDoneIsFinishedByTheNextPass(t *testing.T) {
	e := newEnv(t)
	e.halfDone("half")
	e.logs.Reset()
	r := e.sweep()
	if len(e.sw.unfinished) != 0 || kindRow(t, r, "command").Failed != 0 || e.life.calls("finish half") != 1 ||
		!strings.Contains(e.logs.String(), "finished an archive an earlier pass left half done") {
		t.Fatalf("the next pass did not finish it: unfinished=%v %+v\n%s", e.sw.unfinished, r, e.logs.String())
	}
}

// A person restored the half-done job before the next pass: nothing moves it again, whether or not automatic
// archiving is on (not the finisher, and not the ordinary pass either, until it has been back for the threshold).
func TestARestoredHalfDoneJobIsNeverFinishedAgain(t *testing.T) {
	for _, tc := range []struct {
		name     string
		settings seam.StorageSettings
	}{
		{"auto-archive on", seam.StorageSettings{ArchiveCommandJobsAfterHours: 24}},
		{"auto-archive off", seam.StorageSettings{}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e := newEnv(t)
			e.halfDone("restored")
			if err := e.life.Service.Unarchive("restored", "person"); err != nil {
				t.Fatal(err)
			}
			e.settings.set(tc.settings)
			e.logs.Reset()
			e.sweep()
			if e.life.calls("finish ") != 0 || len(e.sw.unfinished) != 0 {
				t.Fatalf("the finisher touched a restored job or kept remembering it: calls=%v unfinished=%v", e.life.log, e.sw.unfinished)
			}
			// The restore time (the envelope's modification time) keeps the ordinary pass off it too, for the whole threshold.
			if !e.hot("restored") || e.life.calls("archive restored") != 1 {
				t.Fatalf("the restored job was moved again: hot=%v calls=%v", e.hot("restored"), e.life.log)
			}
			if tc.settings.ArchiveCommandJobsAfterHours > 0 {
				e.advance(25 * time.Hour) // back for longer than the threshold: it is old again and may go
				if e.sweep(); !e.archived("restored") {
					t.Fatalf("a restored job that stayed for the whole threshold was never archived again: calls=%v", e.life.log)
				}
			}
			if !strings.Contains(e.logs.String(), "half-finished archive dropped") {
				t.Fatalf("the decision to stop was not logged:\n%s", e.logs.String())
			}
		})
	}
}

// With auto-archive off the half-done job is left as it is (it can be finished once the person turns it on).
func TestAHalfDoneJobIsNotFinishedWhileAutoArchiveIsOff(t *testing.T) {
	e := newEnv(t)
	e.halfDone("half")
	e.settings.set(seam.StorageSettings{})
	e.sweep()
	if e.life.calls("finish ") != 0 || len(e.sw.unfinished) != 1 {
		t.Fatalf("finished with auto-archive off: calls=%v unfinished=%v", e.life.log, e.sw.unfinished)
	}
	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24})
	e.sweep()
	if e.life.calls("finish half") != 1 || len(e.sw.unfinished) != 0 {
		t.Fatalf("not finished once auto-archive was on: calls=%v unfinished=%v", e.life.log, e.sw.unfinished)
	}
}

// A person archived a job while its result was owed (the sweep never does); the finisher applies the same
// never-touch list and leaves it alone until the result is delivered.
func TestAHalfDoneJobWhoseResultIsOwedIsNotFinished(t *testing.T) {
	e := newEnv(t)
	transferred := &seam.JobWaiter{State: seam.JobWaiterTerminal, TransferCommandID: "cmd-id"}
	e.committed.set(false, nil)
	e.write("owes", "command", jobfiles.StateDone, e.commandBody("owes", transferred, &seam.JobResultOutboxRecord{State: seam.JobResultEnrolled}))
	if err := e.life.Service.Archive("owes", "person"); err != nil {
		t.Fatal(err)
	}
	e.sw.unfinished["owes"] = struct{}{}
	e.advance(25 * time.Hour)
	e.sweep()
	if e.life.calls("finish ") != 0 || len(e.sw.unfinished) != 1 {
		t.Fatalf("finished an archive whose result is owed: calls=%v unfinished=%v", e.life.log, e.sw.unfinished)
	}
	e.committed.set(true, nil) // the parent's transcript now shows the result
	e.sweep()
	if e.life.calls("finish owes") != 1 || len(e.sw.unfinished) != 0 {
		t.Fatalf("not finished once the result was delivered: calls=%v unfinished=%v", e.life.log, e.sw.unfinished)
	}
}

// A restore that lands between the finisher's check and its call is refused by the lifecycle under the placement lock.
func TestARestoreRightBeforeTheFinishMovesNothing(t *testing.T) {
	e := newEnv(t)
	e.halfDone("raced")
	e.life.beforeFinish = func(id string) {
		if err := e.life.Service.Unarchive(id, "person"); err != nil {
			t.Error(err)
		}
	}
	e.logs.Reset()
	r := e.sweep()
	if !e.hot("raced") || e.archived("raced") || len(e.sw.unfinished) != 0 || kindRow(t, r, "command").Failed != 0 {
		t.Fatalf("the finisher moved a job a person had just restored: hot=%v unfinished=%v %+v", e.hot("raced"), e.sw.unfinished, r)
	}
	if !strings.Contains(e.logs.String(), "restored since it was checked") {
		t.Fatalf("no log of the refusal:\n%s", e.logs.String())
	}
}

func TestLeftoverTempFilesInTheJobArchiveAreRemovedAfterADayOnlyWhileAutoArchiveIsOn(t *testing.T) {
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
	fresh := put("jobs/archive/.job.json.456.tmp", time.Hour)
	plain := put("jobs/archive/real.json", 48*time.Hour)
	hot := put("jobs/.job.json.1.tmp", 48*time.Hour) // not the archive folder: not this cleanup's business
	// Transcript folders are out of this release's scope: a day-old temp there is left for the person's own archive path.
	tx1 := put("transcripts/archive/.gen-aa.jsonl.gz.9.tmp", 48*time.Hour)
	tx2 := put("transcripts/archive/expanded/.gen-aa.jsonl.5.tmp", 48*time.Hour)

	// With auto-archive off (0 = never) the pass removes nothing at all.
	e.settings.set(seam.StorageSettings{})
	e.sweep()
	for _, kept := range []string{old1, fresh, plain, hot, tx1, tx2} {
		if !exists(kept) {
			t.Errorf("%s was removed while auto-archive is off", kept)
		}
	}

	e.settings.set(seam.StorageSettings{ArchiveCommandJobsAfterHours: 24})
	e.sweep()
	if exists(old1) {
		t.Errorf("%s is a day-old leftover in jobs/archive and should be removed", old1)
	}
	for _, kept := range []string{fresh, plain, hot, tx1, tx2} {
		if !exists(kept) {
			t.Errorf("%s must be kept", kept)
		}
	}
	if !strings.Contains(e.logs.String(), "storage sweep removed leftover temporary files") || !strings.Contains(e.logs.String(), "removed=1") {
		t.Fatalf("no INFO with the count:\n%s", e.logs.String())
	}
}
