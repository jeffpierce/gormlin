package dag

import (
	"context"
	"encoding/json"
	"errors"
	"log/slog"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
)

func TestPinnedRunAttemptPreservesExactEvidenceAndDetectsABA(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	before := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Definition: json.RawMessage(`{"title":"Example","tasks":[{"key":"one"}]}`)}
	if err = s.persist(before); err != nil {
		t.Fatal(err)
	}
	expected, err := h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	after, err := cloneRun(before)
	if err != nil {
		t.Fatal(err)
	}
	after.State = "held"
	attempt, err := preparePinnedRunAttempt(ctx, h.Jobs, expected, before, after)
	if err != nil {
		t.Fatal(err)
	}
	defer attempt.pin.Close()
	matched, entered, err := writePinnedRunAttempt(ctx, attempt)
	if err != nil || !matched || !entered {
		t.Fatalf("pinned write: %v %v %v", matched, entered, err)
	}
	if attempt.notice != nil {
		attempt.notice()
	}
	if ok, err := h.Jobs.ConfirmActiveReplacement(ctx, attempt.prepared); err != nil || !ok {
		t.Fatalf("sync exact attempt: %v %v", ok, err)
	}
	other := attempt.prepared
	other.Cause = "intervening write"
	if err = h.Jobs.Write(other); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Write(attempt.prepared); err != nil {
		t.Fatal(err)
	}
	if release, err := attempt.pin.TryCommit(ctx); !errors.Is(err, jobfiles.ErrFinalizationChanged) || release != nil {
		if release != nil {
			release()
		}
		t.Fatalf("ABA allowed original pin to finalize: %v", err)
	}
}

func TestPinnedRunAttemptRejectsChangedPriorEnvelope(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	before := &runDoc{RunID: "run", State: "running", CreatedAt: now()}
	if err = s.persist(before); err != nil {
		t.Fatal(err)
	}
	expected, err := h.Jobs.Read("run")
	if err != nil {
		t.Fatal(err)
	}
	changed := expected
	changed.Cause = "later owner change"
	if err = h.Jobs.Write(changed); err != nil {
		t.Fatal(err)
	}
	after, err := cloneRun(before)
	if err != nil {
		t.Fatal(err)
	}
	after.State = "held"
	if attempt, err := preparePinnedRunAttempt(ctx, h.Jobs, expected, before, after); err == nil || attempt != nil {
		t.Fatalf("changed prior envelope was accepted: %+v %v", attempt, err)
	}
	current, err := h.Jobs.Read("run")
	if err != nil || current.Cause != "later owner change" {
		t.Fatalf("changed envelope was overwritten: %+v %v", current, err)
	}
}
