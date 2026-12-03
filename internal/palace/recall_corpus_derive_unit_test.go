//go:build !palacescale

package palace

// recall_corpus_derive_unit_test.go — the palace.recall unit says where its
// corpus came from (gormlin_bugs:580): corpus_source rebuilt on the first
// recall (with its corpus_rebuild_cause), reused at the same Generation and
// after a checkpoint, derived after a save with changed_memories 1; a recall
// over two databases records the costliest source and the summed changes.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestRecallUnitNamesItsCorpusSource(t *testing.T) {
	ctx := context.Background()
	quiet := slog.New(slog.DiscardHandler)
	store, err := Open(ctx, t.TempDir(), "main", quiet)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	store.mu.Lock()
	err = store.createLocked("second", "corpus source receipt test")
	store.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	var buf bytes.Buffer
	service := NewRecallService(store, nil, nil, nil, slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: slog.LevelDebug})))
	n := 0
	save := func(db, text string) {
		n++
		if _, err := store.MutateMemory(ctx, seam.PalaceMemoryMutation{CommandID: fmt.Sprintf("unit-%d", n), Database: db, Action: "save",
			Memory: seam.PalaceMemory{MemoryType: "note", Subject: text, Content: text + " body"}}); err != nil {
			t.Fatal(err)
		}
	}
	for i := range 5 {
		save("main", fmt.Sprintf("bulbasaur note %d", i))
		save("second", fmt.Sprintf("ivysaur note %d", i))
	}
	options := seam.RecallOptions{Query: "bulbasaur ivysaur", Limit: 5}
	single := func() map[string]any {
		t.Helper()
		buf.Reset()
		if _, err := service.RecallSingle(ctx, seam.PalaceRecallSingleRequest{Database: "main", RecallOptions: options}); err != nil {
			t.Fatal(err)
		}
		return recallUnitFields(t, buf.String())
	}
	want := func(stage string, fields map[string]any, source string, changed float64) {
		t.Helper()
		if fields["corpus_source"] != source || fields["changed_memories"] != changed || fields["corpus_build_ms"] == nil {
			t.Fatalf("%s: unit fields %v, want corpus_source=%s changed_memories=%v and a corpus_build_ms", stage, fields, source, changed)
		}
	}
	first := single()
	want("first recall", first, "rebuilt", 0)
	if first["corpus_rebuild_cause"] != "no_retained_corpus" {
		t.Fatalf("first recall's rebuild cause: %v", first)
	}
	want("same generation", single(), "reused", 0)
	save("main", "bulbasaur evolves")
	want("after a save", single(), "derived", 1)
	if err := store.checkpointOffLock("main", "unit_test"); err != nil {
		t.Fatal(err)
	}
	want("after a checkpoint", single(), "reused", 0)

	buf.Reset()
	if _, err := service.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: options}); err != nil {
		t.Fatal(err)
	}
	want("many, second database first seen", recallUnitFields(t, buf.String()), "rebuilt", 0)
	save("main", "bulbasaur seed")
	save("second", "ivysaur bloom")
	buf.Reset()
	if _, err := service.RecallMany(ctx, seam.PalaceRecallManyRequest{Databases: []string{"main", "second"}, RecallOptions: options}); err != nil {
		t.Fatal(err)
	}
	many := recallUnitFields(t, buf.String())
	want("many, after a save to each", many, "derived", 2)
	t.Logf("palace.recall unit after a save to each of two databases: %v", many)

	// Past the delta limit the rebuild names every changed memory, not
	// where the comparison could have stopped (limit+1).
	service.deltaFloor = 2
	for i := range 5 {
		save("main", fmt.Sprintf("bulbasaur bulk %d", i))
	}
	tooLarge := single()
	want("after 5 saves past a limit of 2", tooLarge, "rebuilt", 5)
	if tooLarge["corpus_rebuild_cause"] != "delta_too_large" {
		t.Fatalf("after 5 saves past a limit of 2: %v", tooLarge)
	}
}

// recallUnitFields is the one palace.recall unit.end record's fields in out.
func recallUnitFields(t *testing.T, out string) map[string]any {
	t.Helper()
	var found []map[string]any
	for _, line := range strings.Split(strings.TrimSpace(out), "\n") {
		var record map[string]any
		if json.Unmarshal([]byte(line), &record) == nil && record["msg"] == "unit.end" && record["unit_kind"] == recallUnitKind {
			fields, _ := record["fields"].(map[string]any)
			found = append(found, fields)
		}
	}
	if len(found) != 1 {
		t.Fatalf("want one palace.recall unit, got %d:\n%s", len(found), out)
	}
	return found[0]
}
