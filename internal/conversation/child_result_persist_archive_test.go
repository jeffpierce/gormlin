package conversation

import (
	"context"
	"encoding/json"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// archivedChildResult captures a child result, then archives the child job;
// without held, the archived file does not hold the result (its write had
// failed before the archive).
func archivedChildResult(t *testing.T, held bool) (*restartProfile, *recordedLog, seam.ChildResultObservation) {
	t.Helper()
	ctx := context.Background()
	p := newRestartProfile(t, ctx)
	logs := &recordedLog{}
	p.log = slog.New(logs)
	p.restart(t, false)
	c := p.admitChild(t, ctx, p.producerIdentity(seam.DAGRunWorkProducerKind, "run-archived"), "worker", true)
	p.capture(t, ctx, &c)
	origin := c.admission.WorkOriginID
	job, err := p.h.Jobs.Read(string(origin))
	if err != nil {
		t.Fatal(err)
	}
	var rec childOriginRecord
	if err = json.Unmarshal(job.Body, &rec); err != nil || len(rec.Results) != 1 {
		t.Fatalf("captured result not in the job file: %d %v", len(rec.Results), err)
	}
	obs := rec.Results[0]
	if !held {
		rec.Results = nil
	}
	job.Body, _ = json.Marshal(rec)
	job.State = jobfiles.StateDone
	if err = p.h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	if err = p.h.Jobs.Archive(job.ID); err != nil {
		t.Fatal(err)
	}
	return p, logs, obs
}

func waitLog(t *testing.T, logs *recordedLog, msgs ...string) (string, map[string]string) {
	t.Helper()
	deadline := time.Now().Add(5 * time.Second)
	for {
		for _, m := range msgs {
			if rec, ok := logs.find(m); ok {
				return m, rec
			}
		}
		if time.Now().After(deadline) {
			t.Fatalf("none of %v was logged", msgs)
		}
		time.Sleep(5 * time.Millisecond)
	}
}

// A retry that finds the child job archived without the result does not say
// the job file holds it: the archive takes no new records, so the retry ends
// with an ERROR naming the archive, and the result is lost at restart.
func TestChildResultRetryOnAnArchiveWithoutTheResultIsNotRecorded(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	p, logs, obs := archivedChildResult(t, false)
	p.s.persistChildResultLater(obs)
	got, rec := waitLog(t, logs, "conversation.child.result_recorded", "conversation.child.result_record_abandoned")
	if got != "conversation.child.result_record_abandoned" || !strings.Contains(rec["cause"], "archived") || rec["result_id"] != string(obs.ResultID) {
		t.Fatalf("an archive without the result was reported as %s: %v", got, rec)
	}
	if _, ok := logs.find("conversation.child.result_record_retry"); ok {
		t.Fatal("an archived job was retried; it takes no new records")
	}
}

// A retry that finds the result in the archived job file is verified
// retention: recorded, with nothing written.
func TestChildResultRetryOnAnArchiveHoldingTheResultIsRecorded(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	p, logs, obs := archivedChildResult(t, true)
	p.s.persistChildResultLater(obs)
	got, rec := waitLog(t, logs, "conversation.child.result_recorded", "conversation.child.result_record_abandoned")
	if got != "conversation.child.result_recorded" || rec["written"] != "false" {
		t.Fatalf("an archive holding the result was reported as %s: %v", got, rec)
	}
}

// The foreground write keeps its existing answer for an archived job without
// the result: one INFO that it stays in memory, and no background retry.
func TestChildResultKeptOnAnArchiveWithoutTheResultSaysItStaysInMemory(t *testing.T) {
	p, logs, obs := archivedChildResult(t, false)
	p.s.keepChildResultRetained(context.Background(), obs)
	rec, ok := logs.find("conversation.child.result_record_skipped")
	if !ok || !strings.Contains(rec["effect"], "memory") {
		t.Fatalf("an archive without the result was not said to leave it in memory: %v %v", rec, ok)
	}
	if _, ok := logs.find("conversation.child.result_record_failed"); ok {
		t.Fatal("an archived job started a background retry; it takes no new records")
	}
}

// When the homes' close runs out of time with a record still being written,
// the close's error names that record, so shutdown's ERROR says which result
// is not in its job file even though the blocked write never logged.
func TestCloseThatRunsOutOfTimeNamesTheRecordStillBeingWritten(t *testing.T) {
	old := childResultPersistDelays
	childResultPersistDelays = []time.Duration{0, time.Hour}
	t.Cleanup(func() { childResultPersistDelays = old })
	h := openClosableHomes(t)
	s := NewStore(h, slog.New(&recordedLog{}))
	first, release := make(chan struct{}), make(chan struct{})
	attempts := 0
	s.recordLater("result", "result-stuck", "origin-stuck", func(context.Context) (bool, error) {
		attempts++
		if attempts == 1 {
			close(first)
			return false, context.DeadlineExceeded
		}
		<-release // the last write at close blocks
		return true, nil
	})
	<-first
	ctx, cancel := context.WithTimeout(context.Background(), 100*time.Millisecond)
	defer cancel()
	err := h.CloseWithin(ctx)
	close(release)
	if err == nil || !strings.Contains(err.Error(), "result_id=result-stuck") || !strings.Contains(err.Error(), "child_origin_id=origin-stuck") {
		t.Fatalf("a close that ran out of time did not name the record still being written: %v", err)
	}
	again, cancelAgain := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancelAgain()
	if err = h.CloseWithin(again); err != nil {
		t.Fatalf("close after the write finished: %v", err)
	}
}
