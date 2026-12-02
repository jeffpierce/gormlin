//go:build !palacescale

package palace

// journal_checkpoint_trim_cohort_test.go - a checkpoint's receipt trim never
// changes what PinnedCohortFromStore selects (review of 834bd191e). A receipt
// key is the writer and command_id (receiptKeyFor), so an embed under another
// model that reuses them replaces a receipt whatever its model. Made during an
// encode, it can replace the receipt the trim kept as a model's pin after the
// trim dropped that model's older ones; that checkpoint is abandoned and the
// next one trims. The same model re-embedding the pinned key lets it proceed.

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"strings"
	"testing"
)

const cohortOtherModel = "other-embed"

// cohortTestServer embeds in the model it is asked for: three dimensions for
// test-embed, four for any other model.
func cohortTestServer(t *testing.T) string {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var request struct {
			Model string `json:"model"`
		}
		if r.URL.Path != "/api/embed" || json.NewDecoder(r.Body).Decode(&request) != nil {
			http.NotFound(w, r)
			return
		}
		vector := "[0.3,0.5,0.7,0.9]"
		if canonicalEmbeddingModel(request.Model) == "test-embed" {
			vector = "[0.3,0.5,0.7]"
		}
		fmt.Fprintf(w, `{"model":%q,"embeddings":[%s]}`, request.Model, vector)
	}))
	t.Cleanup(server.Close)
	return server.URL
}

func cohortUseModel(store *Store, url, model string, revision uint64) {
	store.ConfigureEmbedding(EmbeddingConfig{Revision: revision, OllamaURL: url, Model: model, TimeoutSeconds: 10})
}

// cohortTrimStore embeds one memory under test-embed as m-old, then as
// m-pinned, then receiptDebugTail times under other-embed: a trim keeps
// m-pinned as test-embed's pinned receipt and drops m-old, its only fallback.
func cohortTrimStore(t *testing.T) (*Store, string, *syncBuffer, string, int64) {
	t.Helper()
	store, dir, logs := stateTestStore(t)
	setCheckpointFloor(store, 1<<40)
	url := cohortTestServer(t)
	cohortUseModel(store, url, "test-embed:latest", 1)
	id := engineTestSave(t, store, "save", "cohort", "the memory every embed here re-embeds")
	stateTestEmbed(t, store, "m-old", id)
	stateTestEmbed(t, store, "m-pinned", id)
	cohortUseModel(store, url, cohortOtherModel, 2)
	for i := 0; i < receiptDebugTail; i++ {
		stateTestEmbed(t, store, fmt.Sprintf("n-%d", i), id)
	}
	return store, dir, logs, url, id
}

// cohortPins is PinnedCohortFromStore's answer for both spellings of
// test-embed and for other-embed.
func cohortPins(store *Store) string {
	var b strings.Builder
	for _, model := range []string{"test-embed:latest", "test-embed", cohortOtherModel} {
		cohort, source := PinnedCohortFromStore(store, model)
		fmt.Fprintf(&b, "%s=%+v/%s ", model, cohort, source)
	}
	return b.String()
}

// reopenedPins opens a copy of dir's files as they are now and returns its
// pins and an image of its engine.
func reopenedPins(t *testing.T, dir string) (string, *snapshotData) {
	t.Helper()
	reopened, err := Open(context.Background(), crashCopy(t, dir), "main", slog.New(slog.NewTextHandler(&syncBuffer{}, nil)))
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	reopened.mu.Lock()
	engine, err := reopened.loadEngineLocked("main")
	reopened.mu.Unlock()
	if err != nil {
		t.Fatal(err)
	}
	return cohortPins(reopened), engineImage(t, engine)
}

func cohortFileBytes(t *testing.T, path string) []byte {
	t.Helper()
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return raw
}

// checkpointLines is the checkpoint log lines, for a failure message.
func checkpointLines(text string) string {
	var out []string
	for _, line := range strings.Split(text, "\n") {
		if strings.Contains(line, "palace checkpoint") {
			out = append(out, line)
		}
	}
	return strings.Join(out, "\n")
}

var pinAbandonLine = regexp.MustCompile(`level=INFO msg="palace checkpoint abandoned" module=palace operation=checkpoint ` +
	`database=main trigger=wal_size sequence=\d+ cause=carried_receipt_replaced_pinned_receipt receipt_key=\S+ ` +
	`old_model=test-embed new_model=other-embed carried_frames=1 encode_ms=\d+ lock_hold_ms=\d+ ` +
	`effect="checkpoint skipped; next checkpoint trims"`)

// TestCheckpointTrimAbandonedWhenACarriedEmbedReplacesAPin is the reviewer's
// case. While a wal_size checkpoint encodes, an embed under other-embed reuses
// m-pinned's writer and command_id. Swapping in the trimmed snapshot would
// leave test-embed with no receipt (config_model_only); the checkpoint is
// abandoned instead with one INFO, nothing changes in memory or on disk, and
// the next checkpoint trims with test-embed still pinned, now by m-old.
func TestCheckpointTrimAbandonedWhenACarriedEmbedReplacesAPin(t *testing.T) {
	store, dir, logs, _, id := cohortTrimStore(t)
	full, _ := publishedNow(store, "main")
	oldKey := receiptKeyOf(t, full, "m-old")
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", id) // the checkpoint captures 67 receipts and drops m-old and n-0
	<-held
	setCheckpointFloor(store, 1<<40)
	stateTestEmbed(t, store, "m-pinned", id) // under other-embed: replaces test-embed's pinned receipt
	before, beforeRecord := publishedNow(store, "main")
	pins := cohortPins(store)
	if cohort, source := PinnedCohortFromStore(store, "test-embed:latest"); source != PinnedCohortSourceEmbedReceipt ||
		cohort != cohortFromProfile(full.EmbeddingReceipts[oldKey].Profile) || cohort.Dimensions != 3 {
		t.Fatalf("untrimmed, m-old should pin test-embed: %+v/%s", cohort, source)
	}
	snapshot, journal := cohortFileBytes(t, filepath.Join(dir, "main.gob")), cohortFileBytes(t, journalPath(dir, "main"))
	close(release)
	store.ckpt.wg.Wait()

	if got := cohortPins(store); got != pins {
		t.Fatalf("the checkpoint changed the pinned cohort:\nbefore %s\nafter  %s\n%s", pins, got, checkpointLines(logs.String()))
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
	text := logs.String()
	if !pinAbandonLine.MatchString(text) || strings.Count(text, "palace checkpoint abandoned") != 1 || strings.Contains(text, "trimmed embedding receipts") {
		t.Fatalf("want one abandon INFO naming the replaced pin and no trim:\n%s", checkpointLines(text))
	}
	if got, image := reopenedPins(t, dir); got != pins || !reflect.DeepEqual(image, engineImage(t, before)) {
		t.Fatalf("the files reopen differently: pins %s (want %s), engine %q differs", got, pins, firstEngineDifference(image, engineImage(t, before)))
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
	disk := diskSnapshot(t, dir)
	if kept, ok := disk.EmbeddingReceipts[oldKey]; !ok || canonicalEmbeddingModel(kept.Profile.Model) != "test-embed" || len(disk.EmbeddingReceipts) >= len(before.EmbeddingReceipts) {
		t.Fatalf("the trimmed snapshot should keep m-old as test-embed's pin (present=%v, %d of %d receipts)", ok, len(disk.EmbeddingReceipts), len(before.EmbeddingReceipts))
	}
	if got := cohortPins(store); got != pins {
		t.Fatalf("the next checkpoint changed the pinned cohort:\nbefore %s\nafter  %s", pins, got)
	}
	trimmed, _ := publishedNow(store, "main")
	if got, image := reopenedPins(t, dir); got != pins || !reflect.DeepEqual(image, engineImage(t, trimmed)) {
		t.Fatalf("after the next checkpoint the files reopen differently: pins %s (want %s)", got, pins)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}
	if got, _ := reopenedPins(t, dir); got != pins {
		t.Fatalf("pinned cohort changed across Close and reopen:\nbefore %s\nafter  %s", pins, got)
	}
	t.Logf("pins: %s\n%s", pins, checkpointLines(logs.String()))
}

// TestCheckpointTrimProceedsWhenTheCarriedEmbedKeepsTheModel: m-pinned
// re-embedded under test-embed during the encode supersedes the pinned receipt
// it replaces, so the trim commits and every pin is the untrimmed engine's, at
// the swap and after a reopen.
func TestCheckpointTrimProceedsWhenTheCarriedEmbedKeepsTheModel(t *testing.T) {
	store, dir, logs, url, id := cohortTrimStore(t)
	full, _ := publishedNow(store, "main")
	oldKey, pinKey := receiptKeyOf(t, full, "m-old"), receiptKeyOf(t, full, "m-pinned")
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", id)
	<-held
	setCheckpointFloor(store, 1<<40)
	cohortUseModel(store, url, "test-embed:latest", 3)
	stateTestEmbed(t, store, "m-pinned", id) // test-embed again: a newer receipt on the pinned key
	before, _ := publishedNow(store, "main")
	pins := cohortPins(store)
	close(release)
	store.ckpt.wg.Wait()

	text := logs.String()
	if !trimmedLine.MatchString(text) || strings.Contains(text, "palace checkpoint abandoned") {
		t.Fatalf("want the trim to commit with no abandon:\n%s", checkpointLines(text))
	}
	if _, ok := diskSnapshot(t, dir).EmbeddingReceipts[oldKey]; ok {
		t.Fatal("the trimmed snapshot still holds m-old")
	}
	after, _ := publishedNow(store, "main")
	if after == before || !reflect.DeepEqual(after.EmbeddingReceipts[pinKey], before.EmbeddingReceipts[pinKey]) {
		t.Fatal("the swap did not publish the trimmed engine with the carried receipt")
	}
	if got := cohortPins(store); got != pins {
		t.Fatalf("the trim changed the pinned cohort:\nuntrimmed %s\ntrimmed   %s", pins, got)
	}
	if got, image := reopenedPins(t, dir); got != pins || !reflect.DeepEqual(image, engineImage(t, after)) {
		t.Fatalf("the files reopen differently: pins %s (want %s)", got, pins)
	}
	t.Logf("pins: %s\n%s", pins, checkpointLines(text))
}
