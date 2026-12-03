//go:build !palacescale

package palace

// journal_checkpoint_trim_cohort_test.go - a checkpoint's receipt trim never
// changes what PinnedCohortFromStore selects (review of 834bd191e). A receipt is
// keyed by writer, command_id and canonical model (embeddingReceiptKey), so an
// embed under another model that reuses a pinned receipt's command_id adds a
// receipt beside it and the trim commits. The abandon path, for a carried
// receipt that does replace a pinned key, is covered in
// journal_checkpoint_trim_abandon_test.go.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"reflect"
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

// TestCheckpointTrimProceedsWhenACarriedEmbedUnderAnotherModelReusesAPinnedCommand:
// while a wal_size checkpoint encodes, an embed under other-embed reuses
// m-pinned's writer and command_id. The key carries the model, so the receipt is
// added beside test-embed's pinned one: the trim commits (one trimmed INFO, no
// abandon), test-embed stays pinned by m-pinned, and the files reopen to the same
// pins. Before the model joined the key this replaced the pin and the checkpoint
// had to be abandoned.
func TestCheckpointTrimProceedsWhenACarriedEmbedUnderAnotherModelReusesAPinnedCommand(t *testing.T) {
	store, dir, logs, _, id := cohortTrimStore(t)
	full, _ := publishedNow(store, "main")
	oldKey, pinKey := receiptKeyOf(t, full, "m-old"), receiptKeyOf(t, full, "m-pinned")
	held, release := holdNextCheckpoint(store)
	stateTestEmbed(t, store, "trigger", id) // the checkpoint captures 67 receipts and drops m-old and n-0
	<-held
	setCheckpointFloor(store, 1<<40)
	stateTestEmbed(t, store, "m-pinned", id) // under other-embed: a second receipt for the command, not a replacement
	before, _ := publishedNow(store, "main")
	if len(before.EmbeddingReceipts) != len(full.EmbeddingReceipts)+2 {
		t.Fatalf("the carried embed left %d receipts, want %d: it replaced one", len(before.EmbeddingReceipts), len(full.EmbeddingReceipts)+2)
	}
	pins := cohortPins(store)
	if cohort, source := PinnedCohortFromStore(store, "test-embed:latest"); source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 3 {
		t.Fatalf("the carried embed moved test-embed's pin: %+v/%s", cohort, source)
	}
	close(release)
	store.ckpt.wg.Wait()

	text := logs.String()
	if !trimmedLine.MatchString(text) || strings.Contains(text, "palace checkpoint abandoned") {
		t.Fatalf("want the trim to commit with no abandon:\n%s", checkpointLines(text))
	}
	disk := diskSnapshot(t, dir)
	if _, ok := disk.EmbeddingReceipts[oldKey]; ok {
		t.Fatal("the trimmed snapshot still holds m-old")
	}
	if kept, ok := disk.EmbeddingReceipts[pinKey]; !ok || canonicalEmbeddingModel(kept.Profile.Model) != "test-embed" {
		t.Fatalf("the trimmed snapshot lost m-pinned, test-embed's pinned receipt (present=%v)", ok)
	}
	after, _ := publishedNow(store, "main")
	commands := 0
	for _, receipt := range after.EmbeddingReceipts {
		if receipt.CommandID == "m-pinned" {
			commands++
		}
	}
	if after == before || commands != 2 {
		t.Fatalf("the swap did not publish the trimmed engine with both m-pinned receipts (same engine=%v, m-pinned receipts=%d)", after == before, commands)
	}
	if got := cohortPins(store); got != pins {
		t.Fatalf("the trim changed the pinned cohort:\nuntrimmed %s\ntrimmed   %s", pins, got)
	}
	if got, image := reopenedPins(t, dir); got != pins || !reflect.DeepEqual(image, engineImage(t, after)) {
		t.Fatalf("the files reopen differently: pins %s (want %s)", got, pins)
	}
	t.Logf("pins: %s\n%s", pins, checkpointLines(text))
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
