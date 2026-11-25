package palace

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// A clock step back must not make status show, or Stop act on, an older run:
// runs order by their saved sequence (K3 row 13), and Stop is safe to repeat
// on a run that already stopped (gormlin:189).
func TestIndexCurrentRunFollowsSequenceNotClockAndStopIsIdempotent(t *testing.T) {
	ctx := context.Background()
	var logs bytes.Buffer
	store, err := Open(ctx, t.TempDir(), "prime", slog.New(slog.NewJSONHandler(&logs, nil)))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	run := func(id string, seq uint64, created string) indexRun {
		return indexRun{RunID: id, CommandID: "start-" + id, Database: "prime", Archive: "active", Mode: "missing", State: indexStateStopped,
			Sequence: seq, Attempt: 1, Revision: 1, CreatedAt: created, Targets: map[int64]indexTarget{}, Issues: map[int64]indexIssue{}}
	}
	store.mu.Lock()
	engine, err := store.readExistingEngineLocked("prime")
	if err != nil {
		store.mu.Unlock()
		t.Fatal(err)
	}
	candidate := cloneSnapshot(engine)
	candidate.IndexRuns["legacy"] = run("legacy", 0, "2027-06-01T00:00:00Z")
	candidate.IndexRuns["older"] = run("older", 1, "2026-11-25T10:00:00Z")
	candidate.IndexRuns["newer"] = run("newer", 2, "2026-11-25T09:00:00Z") // saved after the clock stepped back
	if next := nextIndexRunSequence(candidate); next != 3 {
		t.Fatalf("next run sequence = %d, want 3", next)
	}
	store.engines["prime"] = candidate
	err = store.saveSnapshotLocked("prime")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	owner := NewIndexService(ctx, store)
	defer owner.Close()

	status, err := owner.ReadIndex(ctx, seam.PalaceIndexQuery{Database: "prime"})
	if err != nil || status.Run == nil || status.Run.RunID != "newer" {
		t.Fatalf("status = %+v, %v; want run newer", status.Run, err)
	}
	for _, command := range []string{"stop-1", "stop-2"} {
		stopped, err := owner.ControlIndex(ctx, seam.PalaceIndexControl{CommandID: command, Database: "prime", Action: "stop"})
		if err != nil || stopped.RunID != "newer" || stopped.State != indexStateStopped {
			t.Fatalf("%s = %+v, %v; want newer returned unchanged", command, stopped, err)
		}
	}
	for _, want := range []string{`"purpose":"control_stop"`, `"run_id":"newer"`, `"order_basis":"run_sequence"`, `"outcome":"unchanged"`} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("log lacks %s:\n%s", want, logs.String())
		}
	}
}
