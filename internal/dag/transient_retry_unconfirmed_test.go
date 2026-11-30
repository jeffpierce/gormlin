package dag

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// An automatic retry whose save could not be confirmed is handed back to the
// caller with the store's unconfirmed-write cause, not taken as a refusal that
// moves the task to its next wait. An ordinary refusal is still handled here.
func TestUnconfirmedTransientStartIsHandedBack(t *testing.T) {
	unconfirmed := fmt.Errorf("retry: %w", &runWriteDispositionError{RunID: "run", AttemptedHere: true, Cause: errors.New("synthetic read-back failure")})
	got := transientStartUnsettled(context.Background(), unconfirmed)
	if got == nil {
		t.Fatal("an unconfirmed retry save was taken as a refusal")
	}
	var typed seam.TypedError
	if !errors.As(got, &typed) || typed.Code != seam.CodeDAGHeld || typed.UnderlyingCause.Type != "run_write_unconfirmed" {
		t.Fatalf("handed-back error lacks the unconfirmed-write cause: %v", got)
	}
	notEntered := &runWriteDispositionError{RunID: "run", AttemptedHere: false, Cause: errors.New("synthetic refusal before the write")}
	for _, refused := range []error{notEntered, held("retry_refused", "synthetic refusal")} {
		if err := transientStartUnsettled(context.Background(), refused); err != nil {
			t.Fatalf("an ordinary refusal was handed back: %v", err)
		}
	}
	closed, cancel := context.WithCancel(context.Background())
	cancel()
	if err := transientStartUnsettled(closed, held("retry_refused", "synthetic refusal")); !errors.Is(err, context.Canceled) {
		t.Fatalf("closed context: %v", err)
	}
}

// A refused automatic start whose next-wait save fails is handed back, with
// the store's write disposition as its cause, for the caller to hold the run
// once. Nothing is logged here: the run's hold is the one report.
func TestRefusedStartWhoseSaveFailsIsHandedBack(t *testing.T) {
	h, err := homes.Open(t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	var logs bytes.Buffer
	s := &Store{homes: h, log: slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))}
	// One task waiting after its first transient wait, so the refusal's next
	// wait is a change the store has to save.
	run := &runDoc{RunID: "run", State: "running", CreatedAt: now(), Tasks: []*taskDoc{{ID: "task", State: "pending", Current: "attempt",
		Attempts: []*attemptDoc{{ID: "attempt", Ordinal: 1, State: "failed"}},
		Retry:    &transientRetryDoc{Waiting: true, AttemptID: "attempt", Cause: "synthetic transient", Waits: 1}}}}
	if err = s.persist(run); err != nil {
		t.Fatal(err)
	}
	s.reg = registry{loaded: true, runs: map[seam.OpaqueID]*runDoc{"run": run}}
	name, err := h.Files.Path("jobs/dag/run.json")
	if err != nil {
		t.Fatal(err)
	}
	if err = os.Rename(name, filepath.Join(t.TempDir(), "saved-run.json")); err != nil {
		t.Fatal(err)
	}
	if err = os.Mkdir(name, 0700); err != nil { // the run's file can no longer be written
		t.Fatal(err)
	}
	got := s.transientStartRefused(context.Background(), "run", dueWait{task: "task", attempt: "attempt", cause: "synthetic transient"}, held("retry_refused", "synthetic refusal"))
	var disposition *runWriteDispositionError
	if !errors.As(got, &disposition) || disposition.RunID != "run" {
		t.Fatalf("the failed save was not handed back with its write disposition: %#v", got)
	}
	t.Logf("handed back: %v", got)
	if strings.Contains(logs.String(), "level=WARN") {
		t.Fatalf("the failed save was also reported here:\n%s", logs.String())
	}
}
