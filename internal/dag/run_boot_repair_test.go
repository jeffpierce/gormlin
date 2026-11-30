package dag

import (
	"context"
	"errors"
	"log/slog"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func bootRepairFixture(t *testing.T) (*homes.Homes, *runDoc, jobfiles.Job) {
	t.Helper()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	run := &runDoc{RunID: "boot-repair", State: "held", Title: "example", CreatedAt: now(), Tasks: []*taskDoc{{State: "failed"}, {State: "pending"}}}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read(string(run.RunID))
	if err != nil {
		t.Fatal(err)
	}
	job.State, job.Cause = jobfiles.StateInterrupted, "older boot interruption"
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	job, err = h.Jobs.Read(string(run.RunID))
	if err != nil {
		t.Fatal(err)
	}
	return h, run, job
}

func TestPinnedBootRepairExactAndCancelledRetry(t *testing.T) {
	ctx := context.Background()
	h, run, expected := bootRepairFixture(t)
	attempt, err := preparePinnedBootRepair(ctx, h.Jobs, expected, run)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	if attempt.next == run || !reflect.DeepEqual(attempt.expected, expected) || !reflect.DeepEqual(attempt.prepared.Body, expected.Body) ||
		attempt.prepared.Title != expected.Title || attempt.prepared.Owner != expected.Owner || !attempt.prepared.CreatedAt.Equal(expected.CreatedAt) {
		t.Fatal("boot repair did not freeze the exact envelope and run")
	}
	matched, entered, err := writePinnedRunAttempt(ctx, attempt)
	if err != nil || !matched || !entered {
		t.Fatalf("write boot repair: matched=%v entered=%v err=%v", matched, entered, err)
	}
	if attempt.notice != nil {
		attempt.notice()
		attempt.notice = nil
	}
	// Simulate a lost acknowledgement: cancellation cannot consume the exact
	// attempted envelope or release its pin; a later retry confirms it.
	cancelled, cancel := context.WithCancel(ctx)
	cancel()
	if ok, err := h.Jobs.ConfirmActiveReplacement(cancelled, attempt.prepared); ok || !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled confirmation = %v, %v", ok, err)
	}
	if ok, err := h.Jobs.ConfirmActiveReplacement(ctx, attempt.prepared); err != nil || !ok {
		t.Fatalf("confirm exact repair = %v, %v", ok, err)
	}
	release, err := attempt.pin.TryCommit(ctx)
	if err != nil {
		t.Fatal(err)
	}
	release()
	got, err := h.Jobs.Read(string(run.RunID))
	if err != nil || got.State != jobfiles.StateHeld || got.Cause != "blocked_by_failed_tasks" || !reflect.DeepEqual(got.Body, expected.Body) {
		t.Fatalf("saved repair lost identity: %+v %v", got, err)
	}
}

func TestPinnedBootRepairRejectsInterveningABA(t *testing.T) {
	ctx := context.Background()
	h, run, expected := bootRepairFixture(t)
	peer, err := homes.Open(h.Files.Root(), nil)
	if err != nil {
		t.Fatal(err)
	}
	attempt, err := preparePinnedBootRepair(ctx, h.Jobs, expected, run)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	matched, entered, err := writePinnedRunAttempt(ctx, attempt)
	if err != nil || !matched || !entered {
		t.Fatalf("write boot repair: %v %v %v", matched, entered, err)
	}
	if attempt.notice != nil {
		attempt.notice()
		attempt.notice = nil
	}
	changed := attempt.prepared
	changed.Cause = "intervening peer writer"
	if err = peer.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	current, err := peer.Jobs.Read(string(run.RunID))
	if err != nil {
		t.Fatal(err)
	}
	matched, _, notice, err := peer.Jobs.ReplaceActiveIfUnchangedDeferred(ctx, current, attempt.prepared)
	if notice != nil {
		notice()
	}
	if err != nil || !matched {
		t.Fatalf("restore attempted bytes: %v %v", matched, err)
	}
	if ok, err := h.Jobs.ConfirmActiveReplacement(ctx, attempt.prepared); err != nil || !ok {
		t.Fatalf("sync current bytes: %v %v", ok, err)
	}
	if release, err := attempt.pin.TryCommit(ctx); !errors.Is(err, jobfiles.ErrFinalizationChanged) || release != nil {
		if release != nil {
			release()
		}
		t.Fatalf("intervening ABA was accepted: %v", err)
	}
}

func TestPinnedBootRepairRejectsChangedPreimage(t *testing.T) {
	ctx := context.Background()
	h, run, expected := bootRepairFixture(t)
	changed := expected
	changed.Title = "different retained title"
	if err := h.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	if attempt, err := preparePinnedBootRepair(ctx, h.Jobs, expected, run); err == nil || attempt != nil {
		if attempt != nil {
			attempt.pin.Close()
		}
		t.Fatalf("changed retained identity accepted: %+v %v", attempt, err)
	}
	got, err := h.Jobs.Read(string(run.RunID))
	if err != nil || got.Title != changed.Title {
		t.Fatalf("changed job was overwritten: %+v %v", got, err)
	}
}
