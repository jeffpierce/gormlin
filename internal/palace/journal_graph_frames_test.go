//go:build !palacescale

package palace

// journal_graph_frames_test.go — graph link and unlink append one graph frame
// instead of rewriting the snapshot (gormlin_bugs:582): the snapshot file is
// untouched, the receipt says how it was persisted, the files a crash leaves
// reopen exactly, a torn graph frame is cut at reopen, and Close folds every
// graph frame away (rollback safety for the wave 2 build).

import (
	"context"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func graphTestLink(t *testing.T, store *Store, m seam.PalaceGraphMutation) seam.PalaceGraphReceipt {
	t.Helper()
	m.Database = "main"
	if m.Action == "link" && m.Strength == nil {
		strength := 0.7
		m.Strength = &strength
	}
	receipt, err := store.MutateGraph(context.Background(), m)
	if err != nil {
		t.Fatalf("%s %s: %v", m.Action, m.CommandID, err)
	}
	return receipt
}

// edgeRowCount counts stored out-edge rows.
func edgeRowCount(engine *snapshotData) int {
	n := 0
	for _, rows := range engine.OutEdges {
		n += len(rows)
	}
	return n
}

func TestGraphFramesSurviveACrashAndFoldAtClose(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", "beta body")
	c := engineTestSave(t, store, "c", "gamma", "gamma body")
	before, err := os.Stat(filepath.Join(dir, "main.gob"))
	if err != nil {
		t.Fatal(err)
	}
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "ab", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to"})
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "ac", Action: "link", SourceID: a, TargetID: c, RelationType: "depends_on", Bidirectional: true})
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "cc", Action: "link", SourceID: c, TargetID: c, RelationType: "relates_to"})
	if r := graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "ab-again", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to"}); !r.AlreadyPresent {
		t.Fatalf("a repeated link wrote again: %+v", r)
	}
	if r := graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "ac-off", Action: "unlink", SourceID: a, TargetID: c, RelationType: "depends_on", Bidirectional: true}); r.Removed != 2 {
		t.Fatalf("the bidirectional unlink removed %d rows, want 2", r.Removed)
	}
	after, err := os.Stat(filepath.Join(dir, "main.gob"))
	if err != nil || !sameFileStamp(before, after) {
		t.Fatalf("a graph link or unlink rewrote the snapshot (%v)", err)
	}
	if actions := walActions(t, journalPath(dir, "main")); actions[frameKindGraph] != 4 {
		t.Fatalf("journal frames by action = %v, want 4 graph frames", actions)
	}
	text := logs.String()
	applied := 0
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, `msg="palace graph mutation"`) && strings.Contains(line, "outcome=applied") {
			applied++
			if !strings.Contains(line, "persisted=wal_frame wal_sequence=") || !strings.Contains(line, "lock_hold_ms=") {
				t.Fatalf("the graph receipt does not say how it was persisted: %s", line)
			}
		}
	}
	if applied != 4 || strings.Contains(text, "trigger=graph") || strings.Contains(text, "state frame cannot carry") {
		t.Fatalf("want 4 framed graph receipts and no graph checkpoint (applied=%d):\n%s", applied, tail(text, 4000))
	}
	published, _ := publishedNow(store, "main")
	want := engineImage(t, published)
	if want.GraphRevision != 4 || edgeRowCount(want) != 2 || len(want.OutEdges[c]) != 1 {
		t.Fatalf("the published graph is not the one the test made: revision=%d rows=%d", want.GraphRevision, edgeRowCount(want))
	}
	if got, _ := reopenImage(t, crashCopy(t, dir)); !reflect.DeepEqual(got, want) {
		t.Fatalf("the files a crash leaves reopen to a different engine: %s differs", firstEngineDifference(got, want))
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if actions := walActions(t, journalPath(dir, "main")); len(actions) != 0 {
		t.Fatalf("Close left journal frames: %v", actions)
	}
	if !strings.Contains(logs.String(), "operation=checkpoint database=main trigger=close") {
		t.Fatalf("Close did not fold the graph frames:\n%s", tail(logs.String(), 3000))
	}
	if got, _ := reopenImage(t, dir); !reflect.DeepEqual(got, want) {
		t.Fatalf("after Close the Palace reopens to a different engine: %s differs", firstEngineDifference(got, want))
	}
}

// TestTornGraphFrameIsCutAtReopen: a link whose frame reaches disk only in
// part fails with its real error on the receipt; the files reopen without
// it and with nothing else lost; the retried link lands.
func TestTornGraphFrameIsCutAtReopen(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", "beta body")
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "first", Action: "link", SourceID: b, TargetID: a, RelationType: "relates_to"})
	published, _ := publishedNow(store, "main")
	want := engineImage(t, published)
	store.mu.Lock()
	store.ckpt.appendFault = func(_, action string, appended []byte) []byte {
		if action == frameKindGraph {
			return appended[:len(appended)/2]
		}
		return nil
	}
	store.mu.Unlock()
	strength := 0.5
	if _, err := store.MutateGraph(context.Background(), seam.PalaceGraphMutation{CommandID: "torn", Database: "main", Action: "link",
		SourceID: a, TargetID: b, RelationType: "relates_to", Strength: &strength}); err == nil {
		t.Fatal("a link whose frame was cut short succeeded")
	}
	store.mu.Lock()
	store.ckpt.appendFault = nil
	store.mu.Unlock()
	var failure string
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="palace graph mutation"`) && strings.Contains(line, "command_id=torn") && strings.Contains(line, "outcome=failed") {
			failure = line
		}
	}
	if !strings.Contains(failure, "cause=snapshot_save_failed") || !strings.Contains(failure, "injected journal append fault") || !strings.Contains(failure, "lock_hold_ms=") {
		t.Fatalf("the failed link's line does not carry its real error: %q", failure)
	}
	got, reopenLog := reopenImage(t, crashCopy(t, dir))
	if !reflect.DeepEqual(got, want) || !strings.Contains(reopenLog, "journal_repaired=true") {
		t.Fatalf("reopen after a torn graph frame: %q differs, log:\n%s", firstEngineDifference(got, want), tail(reopenLog, 3000))
	}
	graphTestLink(t, store, seam.PalaceGraphMutation{CommandID: "retried", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to"})
	published, _ = publishedNow(store, "main")
	if edgeRowCount(published) != 2 {
		t.Fatalf("the retried link did not land: %d rows", edgeRowCount(published))
	}
	if got, _ := reopenImage(t, crashCopy(t, dir)); !reflect.DeepEqual(got, engineImage(t, published)) {
		t.Fatal("after the retry the files reopen to a different engine")
	}
}

// TestGraphFrameLandedButReportedFailed: the whole frame reaches disk, then
// the append reports a fault (the outcome is uncertain). The link answers
// failed with its real error, the engine is dropped, the files reopen with the
// link in them, and the caller's retry is already_present, never a second row.
func TestGraphFrameLandedButReportedFailed(t *testing.T) {
	store, dir, logs := stateTestStore(t)
	a := engineTestSave(t, store, "a", "alpha", "alpha body")
	b := engineTestSave(t, store, "b", "beta", "beta body")
	store.mu.Lock()
	store.ckpt.appendFault = func(_, action string, appended []byte) []byte {
		if action == frameKindGraph {
			return appended // all of it is written, then the fault is reported
		}
		return nil
	}
	store.mu.Unlock()
	strength := 0.5
	link := seam.PalaceGraphMutation{CommandID: "landed", Database: "main", Action: "link", SourceID: a, TargetID: b, RelationType: "relates_to", Strength: &strength}
	if _, err := store.MutateGraph(context.Background(), link); err == nil {
		t.Fatal("a link whose append reported a fault succeeded")
	}
	store.mu.Lock()
	store.ckpt.appendFault = nil
	store.mu.Unlock()
	if !strings.Contains(logs.String(), "palace journal outcome uncertain") || !strings.Contains(logs.String(), "injected journal append fault") {
		t.Fatalf("no uncertain-outcome WARN with its cause:\n%s", tail(logs.String(), 3000))
	}
	got, _ := reopenImage(t, crashCopy(t, dir))
	if edgeRowCount(got) != 1 || got.GraphRevision != 1 {
		t.Fatalf("the landed frame did not reopen: rows=%d revision=%d", edgeRowCount(got), got.GraphRevision)
	}
	link.CommandID = "landed-retry"
	if r := graphTestLink(t, store, link); !r.AlreadyPresent || r.Added != 0 {
		t.Fatalf("the retry after an uncertain append wrote again: %+v", r)
	}
	published, _ := publishedNow(store, "main")
	if edgeRowCount(published) != 1 || !reflect.DeepEqual(engineImage(t, published), got) {
		t.Fatalf("after the retry the engine is not the reopened one: rows=%d", edgeRowCount(published))
	}
	for _, line := range strings.Split(logs.String(), "\n") {
		if strings.Contains(line, `msg="palace graph mutation"`) || strings.Contains(line, "outcome uncertain") || strings.Contains(line, "cause=journal_uncertain") {
			t.Logf("log: %s", line)
		}
	}
}
