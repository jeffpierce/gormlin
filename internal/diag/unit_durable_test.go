package diag

import (
	"bytes"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// bootSinks wires a handler the way cmd/gormlin/boot.go does: async stderr, a
// retained JSON file sink behind its slot, and the ring, at the default
// floor with the boot hold armed. close flushes the sinks.
func bootSinks(t *testing.T) (h *Handler, ring *Ring, path string, stderr *bytes.Buffer, closeAll func()) {
	t.Helper()
	path = filepath.Join(t.TempDir(), "logs", "gormlin.jsonl")
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		t.Fatal(err)
	}
	file, err := NewRetainedFileSink(path, "json", DefaultLogFileMaxBytes, MaxLogRetentionBudgetBytes, MaxLogRetentionAge)
	if err != nil {
		t.Fatal(err)
	}
	stderr = new(bytes.Buffer)
	async := NewAsyncSink(NewStderrSink(stderr), DefaultStderrQueueCapacity)
	ring = NewRing()
	h = New(async, NewFileSinkSlot(file, "json", path).Handler(), NewRingHandler(ring))
	h.HoldBelowFloor(DefaultBootHoldLimit)
	return h, ring, path, stderr, func() {
		_ = async.CloseWithin(time.Second)
		_ = file.Close()
	}
}

// slowStop ends one synthetic slow act-first stop: a routine completion with
// no effect, carrying the wait as a field.
func slowStop(log *slog.Logger, mark func(*Unit)) {
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.slow_stop", Module: seam.ModuleDiag})
		defer u.End(&err)
		u.SetEffect(seam.EffectNone)
		u.Set("act_first_wait_exceeded_ms", int64(4321))
		mark(u)
		return nil
	}()
}

func fileUnitLines(t *testing.T, path string) []map[string]any {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	var out []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		var rec map[string]any
		if json.Unmarshal([]byte(line), &rec) == nil && rec["msg"] == UnitEventMessage {
			out = append(out, rec)
		}
	}
	return out
}

// A durable end reaches the retained file at the default WARN floor and never
// the ring; an unmarked routine end reaches neither; an operator-actionable
// end reaches both.
func TestUnitDurableMarkReachesTheFileNotRecentProblems(t *testing.T) {
	h, ring, path, stderr, closeAll := bootSinks(t)
	log := slog.New(h)
	slowStop(log, func(*Unit) {})                    // held by the boot hold
	slowStop(log, func(u *Unit) { u.MarkDurable() }) // written through the hold
	if _, ok := h.ReleaseHeld(false); !ok {          // the configured floor is WARN
		t.Fatal("the boot hold was not armed")
	}
	slowStop(log, func(*Unit) {})                               // dropped at the floor
	slowStop(log, func(u *Unit) { u.MarkDurable() })            // written
	slowStop(log, func(u *Unit) { u.MarkOperatorActionable() }) // written and a problem
	slowStop(log, func(u *Unit) { u.MarkDurable(); u.MarkOperatorActionable() })
	closeAll()

	lines := fileUnitLines(t, path)
	var durable, actionable int
	for _, rec := range lines {
		if rec["act_first_wait_exceeded_ms"] != nil {
			t.Fatalf("field escaped its group: %v", rec)
		}
		fields, _ := rec["fields"].(map[string]any)
		if fields["act_first_wait_exceeded_ms"] != float64(4321) {
			t.Fatalf("wait missing from the file record: %v", rec)
		}
		switch {
		case rec["operator_actionable"] == true:
			actionable++
			if rec["level"] != "WARN" {
				t.Fatalf("actionable end at %v, want WARN", rec["level"])
			}
		case rec["durable"] == true:
			durable++
			if rec["level"] != "INFO" {
				t.Fatalf("durable end at %v, want INFO", rec["level"])
			}
		default:
			t.Fatalf("an unmarked routine end reached the file: %v", rec)
		}
	}
	if durable != 2 || actionable != 2 || len(lines) != 4 {
		t.Fatalf("file has %d unit lines (%d durable, %d actionable), want 4 (2, 2)", len(lines), durable, actionable)
	}
	rows, _, _, _, _ := ring.Snapshot(0, 10)
	if len(rows) != 2 {
		t.Fatalf("ring has %d rows, want only the 2 actionable ends", len(rows))
	}
	for _, row := range rows {
		if row.Level != "WARN" || row.Message != "test.slow_stop completed" {
			t.Fatalf("ring row = %+v", row)
		}
	}
	if n := strings.Count(stderr.String(), "msg=unit.end"); n != 4 {
		t.Fatalf("stderr has %d unit lines, want the same 4 as the file", n)
	}
}

// The durable mark never lowers a level: a failure stays ERROR.
func TestUnitDurableMarkKeepsAHigherLevel(t *testing.T) {
	log, sink := unitLogger(slog.LevelWarn)
	func() (err error) {
		_, u := StartUnit(context.Background(), log, UnitSpec{Kind: "test.fail", Module: seam.ModuleDiag})
		defer u.End(&err)
		u.MarkDurable()
		return errWork
	}()
	if recs := unitRecords(sink); len(recs) != 1 || recs[0].Level != slog.LevelError {
		t.Fatalf("durable failure: %d records, want one ERROR", len(recs))
	}
}
