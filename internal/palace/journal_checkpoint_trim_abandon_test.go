//go:build !palacescale

package palace

// journal_checkpoint_trim_abandon_test.go - the checkpoint's abandon path
// (pinClash, t_fix on 834bd191e) once the model is part of the receipt key. A
// carried embed made by this build can no longer replace another model's pinned
// receipt, so the path is reached only by a carried receipt that holds a pinned
// receipt's key: a store written by an older build (bare command_id or the
// writer key, which carry no model) or, with the new key, the same model's
// receipt written with an older SavedAt (the wall clock stepped back). Each case
// commits those receipts as state frames, the shape an embed commit writes, and
// drives a real checkpoint over them.

import (
	"bytes"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// commitReceipt commits one receipt under key to database main as an embed state
// frame, the way embedAttempt's commit does.
func commitReceipt(t *testing.T, store *Store, key string, receipt semanticEmbeddingReceipt) {
	t.Helper()
	hold := store.lockFor("test_receipt_commit", "main")
	defer hold.unlock()
	engine, _, err := store.readEngineLocked("main")
	if err != nil {
		t.Fatal(err)
	}
	c := store.shareLocked("test_receipt_commit", "main", engine)
	candidate := c.next
	c.receipts()[key] = receipt
	store.engines["main"] = candidate
	if _, err := store.saveStateLocked("main", frameKindEmbed, engine, stateTouch{receipts: []string{key}}); err != nil {
		delete(store.engines, "main")
		t.Fatalf("commit receipt %s: %v", key, err)
	}
}

func abandonLine(oldModel, newModel string) *regexp.Regexp {
	return regexp.MustCompile(`level=INFO msg="palace checkpoint abandoned" module=palace operation=checkpoint ` +
		`database=main trigger=wal_size sequence=\d+ cause=carried_receipt_replaced_pinned_receipt receipt_key=(\S+|"[^"]*") ` +
		fmt.Sprintf(`old_model=%s new_model=%s carried_frames=1 `, oldModel, newModel) +
		`encode_ms=\d+ lock_hold_ms=\d+ effect="checkpoint skipped; next checkpoint trims"`)
}

func TestCheckpointTrimAbandonedWhenACarriedReceiptHoldsAPinnedKey(t *testing.T) {
	writer := &seam.WriterStamp{Kind: seam.WriterKindHostAPI}
	cases := []struct {
		name         string
		key          func(command, model string) string
		writer       *seam.WriterStamp
		carriedModel string
		carriedAt    time.Duration
	}{
		{"writer key from an older build, another model", func(c, _ string) string { return receiptKeyFor(writer, c) }, writer, cohortOtherModel, time.Hour},
		{"bare command_id from an older build, another model", func(c, _ string) string { return c }, nil, cohortOtherModel, time.Hour},
		{"model key, same model, older SavedAt (clock stepped back)", embeddingReceiptKeyForTest(writer), writer, "test-embed", 500 * time.Millisecond},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			store, dir, logs := stateTestStore(t)
			setCheckpointFloor(store, 1<<40)
			id := engineTestSave(t, store, "save", "cohort", "the memory every receipt here is for")
			receipt := func(command, model string, dims int, at time.Duration) semanticEmbeddingReceipt {
				return semanticEmbeddingReceipt{CommandID: command, Database: "main", MemoryID: id, SavedAt: pinStamp(at), Writer: tc.writer,
					Profile: seam.PalaceEmbeddingProfile{Model: model, InputScheme: embeddingInputScheme, Dimensions: dims, ConfigRevision: 1}}
			}
			commit := func(command, model string, dims int, at time.Duration) {
				commitReceipt(t, store, tc.key(command, model), receipt(command, model, dims, at))
			}
			// test-embed: m-old, then m-pinned (the pin). other-embed: n-0..n-63, then the trigger.
			commit("m-old", "test-embed", 3, 0)
			commit("m-pinned", "test-embed", 3, time.Second)
			for i := 0; i < receiptDebugTail; i++ {
				commit(fmt.Sprintf("n-%d", i), cohortOtherModel, 4, time.Duration(2+i)*time.Second)
			}
			pins := cohortPins(store)
			held, release := holdNextCheckpoint(store)
			commit("trigger", cohortOtherModel, 4, 66*time.Second) // the checkpoint captures 67 receipts and drops m-old and n-0
			<-held
			setCheckpointFloor(store, 1<<40)
			dims := 3
			if tc.carriedModel == cohortOtherModel {
				dims = 4
			}
			commitReceipt(t, store, tc.key("m-pinned", tc.carriedModel), receipt("m-pinned", tc.carriedModel, dims, tc.carriedAt)) // holds the pinned key
			before, beforeRecord := publishedNow(store, "main")
			pins = cohortPins(store)
			snapshot, journal := cohortFileBytes(t, filepath.Join(dir, "main.gob")), cohortFileBytes(t, journalPath(dir, "main"))
			close(release)
			store.ckpt.wg.Wait()

			text := logs.String()
			if !abandonLine("test-embed", canonicalEmbeddingModel(tc.carriedModel)).MatchString(text) || strings.Count(text, "palace checkpoint abandoned") != 1 || strings.Contains(text, "trimmed embedding receipts") {
				t.Fatalf("want one abandon INFO naming the held pin and no trim:\n%s", checkpointLines(text))
			}
			if after, afterRecord := publishedNow(store, "main"); after != before || afterRecord != beforeRecord {
				t.Fatal("the abandoned checkpoint replaced the published engine")
			}
			if _, err := os.Stat(filepath.Join(dir, "main.gob.checkpoint.tmp")); !os.IsNotExist(err) {
				t.Fatalf("the abandoned checkpoint left its temp file (%v)", err)
			}
			if !bytes.Equal(cohortFileBytes(t, filepath.Join(dir, "main.gob")), snapshot) || !bytes.Equal(cohortFileBytes(t, journalPath(dir, "main")), journal) {
				t.Fatal("the abandoned checkpoint changed the snapshot or the journal")
			}
			if got := cohortPins(store); got != pins {
				t.Fatalf("the abandoned checkpoint changed the pinned cohort:\nbefore %s\nafter  %s", pins, got)
			}
			if got, image := reopenedPins(t, dir); got != pins || !reflect.DeepEqual(image, engineImage(t, before)) {
				t.Fatalf("the files reopen differently: pins %s (want %s)", got, pins)
			}
			// The next checkpoint trims from the receipts the engine holds now.
			setCheckpointFloor(store, 1)
			engineTestSave(t, store, "next", "next", "an append past the limit starts the next checkpoint")
			store.ckpt.wg.Wait()
			setCheckpointFloor(store, 1<<40)
			text = logs.String()
			if strings.Count(text, "palace checkpoint trimmed embedding receipts") != 1 || strings.Count(text, "palace checkpoint abandoned") != 1 {
				t.Fatalf("the next checkpoint did not trim:\n%s", checkpointLines(text))
			}
			if got := cohortPins(store); got != pins {
				t.Fatalf("the next checkpoint changed the pinned cohort:\nbefore %s\nafter  %s", pins, got)
			}
		})
	}
}

// embeddingReceiptKeyForTest binds writer for a case table.
func embeddingReceiptKeyForTest(writer *seam.WriterStamp) func(command, model string) string {
	return func(command, model string) string { return embeddingReceiptKey(writer, command, model) }
}
