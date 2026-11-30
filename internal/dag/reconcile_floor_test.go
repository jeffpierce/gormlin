package dag

import (
	"bufio"
	"context"
	"encoding/json"
	"log/slog"
	"os"
	"path/filepath"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// realDiagLogger is the production shape (cmd/gormlin/boot.go): diag's
// Handler over a JSON file sink and the Recent problems ring, with a
// session attr, at floor and with no debug module selected.
func realDiagLogger(t *testing.T, floor slog.Level) (*slog.Logger, *diag.Ring, func() []map[string]any) {
	t.Helper()
	path := filepath.Join(t.TempDir(), "gormlin.log")
	sink, err := diag.NewFileSink(path, 1<<20, 1)
	if err != nil {
		t.Fatal(err)
	}
	ring := diag.NewRing()
	h := diag.New(sink, diag.NewRingHandler(ring))
	h.SetLevel(floor)
	h.SetModules(nil)
	read := func() []map[string]any {
		if err := sink.Close(); err != nil {
			t.Fatal(err)
		}
		f, err := os.Open(path)
		if err != nil {
			t.Fatal(err)
		}
		defer f.Close()
		var out []map[string]any
		sc := bufio.NewScanner(f)
		sc.Buffer(make([]byte, 1<<20), 1<<20)
		for sc.Scan() {
			var m map[string]any
			if err := json.Unmarshal(sc.Bytes(), &m); err != nil {
				t.Fatalf("log line: %v: %s", err, sc.Text())
			}
			out = append(out, m)
		}
		return out
	}
	return slog.New(h).With("session_id", "session"), ring, read
}

func unitLines(lines []map[string]any, kind string) []map[string]any {
	var out []map[string]any
	for _, l := range lines {
		if l["msg"] == diag.UnitEventMessage && l["unit_kind"] == kind {
			out = append(out, l)
		}
	}
	return out
}

// The persisted no-verdict hold leaves Reconcile through the deferred
// admission notices. At the ERROR floor with no debug module, its
// operator-actionable WARN must still reach the file and Recent problems;
// the routine pass event (completed, INFO) must still follow the floor.
func TestNoVerdictHoldSurvivesErrorFloor(t *testing.T) {
	s, _ := reviewerHoldFixture(t)
	log, ring, read := realDiagLogger(t, slog.LevelError)
	s.log = log
	if err := s.Reconcile(context.Background(), "run"); err != nil {
		t.Fatal(err)
	}
	lines := read()
	holds := unitLines(lines, unitTransition)
	if len(holds) != 1 {
		t.Fatalf("file: transition lines=%d want 1; all=%v", len(holds), lines)
	}
	h := holds[0]
	fields, _ := h["fields"].(map[string]any)
	if h["level"] != "WARN" || h["operator_actionable"] != true || h["outcome"] != "held" || fields["transition"] != "reviewer_hold" {
		t.Fatalf("file: no-verdict hold line: %v", h)
	}
	if n := len(unitLines(lines, unitReconcile)); n != 0 {
		t.Fatalf("file: the routine pass event passed the ERROR floor (%d lines)", n)
	}
	entries, _, _, _, _ := ring.Snapshot(0, 100)
	found := 0
	for _, e := range entries {
		// The ring projects a unit row's message to "<kind> <outcome>", so a
		// unit row is found by its unit_kind attr, not the message.
		if e.Attrs["unit_kind"] == "" {
			continue
		}
		// The ring keeps string attrs only (diag/ring.go flattenAttr), so the
		// row has no operator_actionable flag; the file line above does.
		if e.Attrs["unit_kind"] != unitTransition || e.Level != "WARN" || e.Attrs["fields.transition"] != "reviewer_hold" {
			t.Fatalf("Recent problems row: %+v", e)
		}
		found++
	}
	if found != 1 {
		t.Fatalf("Recent problems: unit rows=%d want 1; entries=%+v", found, entries)
	}
}

// Routine holds keep their severity on the same deferred route: at the ERROR
// floor only the marked hold is written; at INFO both are, the routine one
// at INFO.
func TestDeferredHoldSeverityByFloor(t *testing.T) {
	rows := []transition{
		{name: "worker_hold", held: true, task: "t1", cause: holdCause("operator_wait")},
		{name: "reviewer_hold", held: true, actionable: true, task: "t2", cause: holdCause("review_no_verdict")},
	}
	for _, tc := range []struct {
		floor slog.Level
		want  map[string]string // transition -> level
	}{
		{slog.LevelError, map[string]string{"reviewer_hold": "WARN"}},
		{slog.LevelInfo, map[string]string{"worker_hold": "INFO", "reviewer_hold": "WARN"}},
	} {
		log, _, read := realDiagLogger(t, tc.floor)
		ctx, batch := beginAdmissionNotices(context.Background())
		queueAdmissionNotice(ctx, func() { writeTransitions(ctx, log, "run", rows) })
		finishStandaloneNotices(batch)
		got := map[string]string{}
		for _, l := range unitLines(read(), unitTransition) {
			f, _ := l["fields"].(map[string]any)
			got[f["transition"].(string)] = l["level"].(string)
		}
		if len(got) != len(tc.want) {
			t.Fatalf("floor %v: got %v want %v", tc.floor, got, tc.want)
		}
		for k, v := range tc.want {
			if got[k] != v {
				t.Fatalf("floor %v: got %v want %v", tc.floor, got, tc.want)
			}
		}
	}
}

// A unit ended with endAfterRelease waits for the batch, then is written by
// diag's rule: an unknown effect is a WARN that passes the ERROR floor. A
// panic is recorded on the event and still reaches the caller.
func TestEndAfterReleaseKeepsMustRecord(t *testing.T) {
	log, ring, read := realDiagLogger(t, slog.LevelError)
	ctx, batch := beginAdmissionNotices(context.Background())
	func() {
		var err error
		_, u := startDAGUnit(ctx, log, unitWorktreeOffer)
		defer endAfterRelease(ctx, u, &err)
		u.SetEffect(seam.EffectUnknown)
	}()
	var recovered any
	func() {
		defer func() { recovered = recover() }()
		var err error
		_, u := startDAGUnit(ctx, log, unitReviewStep)
		defer endAfterRelease(ctx, u, &err)
		panic("synthetic")
	}()
	if recovered != "synthetic" {
		t.Fatalf("the work's panic did not reach the caller: %v", recovered)
	}
	if entries, _, _, _, _ := ring.Snapshot(0, 10); len(entries) != 0 {
		t.Fatalf("events left before the owner released: %+v", entries)
	}
	finishStandaloneNotices(batch)
	lines := read()
	offer, step := unitLines(lines, unitWorktreeOffer), unitLines(lines, unitReviewStep)
	if len(offer) != 1 || offer[0]["level"] != "WARN" || offer[0]["effect_state"] != "unknown" {
		t.Fatalf("unknown-effect offer: %v", offer)
	}
	if len(step) != 1 || step[0]["level"] != "ERROR" || step[0]["panicked"] != true {
		t.Fatalf("panicked step: %v", step)
	}
}
