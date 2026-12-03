package palace

// semantic_embed_receipt_key_test.go - Gormlin-native; nothing ported. An
// embedding receipt is keyed by writer, command_id and the canonical embedding
// model (embeddingReceiptKey), so an embed of one command_id under another model
// never replaces the first model's receipt - the receipt the cohort pin and the
// checkpoint trim (receipt_retention.go) may be standing on.

import (
	"context"
	"encoding/json"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// receiptKeyServer answers /api/embed with the model it was asked for; a model
// named n* gets 5 dimensions, any other 3, so two models' pins differ.
func receiptKeyServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Model string `json:"model"`
		}
		if r.URL.Path != "/api/embed" || json.NewDecoder(r.Body).Decode(&req) != nil {
			http.NotFound(w, r)
			return
		}
		vector := []float64{0.3, 0.5, 0.7}
		if len(req.Model) > 0 && req.Model[0] == 'n' {
			vector = []float64{0.1, 0.2, 0.3, 0.4, 0.5}
		}
		_ = json.NewEncoder(w).Encode(map[string]any{"model": req.Model, "embeddings": [][]float64{vector}})
	}))
	t.Cleanup(server.Close)
	return server
}

type receiptKeyFixture struct {
	t     *testing.T
	store *Store
	url   string
	rev   uint64
}

func newReceiptKeyFixture(t *testing.T) *receiptKeyFixture {
	t.Helper()
	store, err := Open(context.Background(), t.TempDir(), "main", slog.New(slog.DiscardHandler))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &receiptKeyFixture{t: t, store: store, url: receiptKeyServer(t).URL}
}

// embed embeds memory id under command under model, as the same caller each time.
func (f *receiptKeyFixture) embed(model, command string, id int64) {
	f.t.Helper()
	f.rev++
	f.store.ConfigureEmbedding(EmbeddingConfig{Revision: f.rev, OllamaURL: f.url, Model: model, TimeoutSeconds: 10})
	if _, err := f.store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{CommandID: command, Database: "main", MemoryID: id}); err != nil {
		f.t.Fatalf("embed %s under %s: %v", command, model, err)
	}
}

func (f *receiptKeyFixture) receipts() map[string]semanticEmbeddingReceipt {
	engine, _ := publishedNow(f.store, "main")
	return engine.EmbeddingReceipts
}

func TestEmbedSameCommandUnderAnotherModelKeepsBothReceipts(t *testing.T) {
	f := newReceiptKeyFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	f.embed("m", "c", id)
	before, source := PinnedCohortFromStore(f.store, "m")
	if source != PinnedCohortSourceEmbedReceipt || before.Dimensions != 3 {
		t.Fatalf("m's pin before the second embed = %+v from %q, want a 3-dimension embed receipt", before, source)
	}
	f.embed("n", "c", id)
	receipts := f.receipts()
	if len(receipts) != 2 {
		t.Fatalf("two models embedded under one command_id left %d receipts, want 2: %v", len(receipts), receiptModels(receipts))
	}
	if after, source := PinnedCohortFromStore(f.store, "m"); after != before || source != PinnedCohortSourceEmbedReceipt {
		t.Fatalf("m's pin changed to %+v from %q after n embedded the same command, want %+v from the embed receipt", after, source, before)
	}
	if pin, source := PinnedCohortFromStore(f.store, "n"); source != PinnedCohortSourceEmbedReceipt || pin.Dimensions != 5 {
		t.Fatalf("n's pin = %+v from %q, want a 5-dimension embed receipt", pin, source)
	}
	// The trim keeps each model's pinned receipt: nothing was dropped here, and the
	// rule still answers the same after the one command_id was used under both.
	if kept, _, dropped := retainEmbeddingReceipts(receipts); dropped != 0 || len(kept) != 2 {
		t.Fatalf("retention kept %d, dropped %d of the two models' receipts", len(kept), dropped)
	}
}

func TestEmbedSameCommandUnderTheSameModelReplacesItsOwnReceipt(t *testing.T) {
	f := newReceiptKeyFixture(t)
	a := engineTestSave(t, f.store, "save-a", "alpha", "alpha body")
	b := engineTestSave(t, f.store, "save-b", "beta", "beta body")
	f.embed("m", "c", a)
	time.Sleep(2 * time.Millisecond)
	f.embed("m", "c", b)
	receipts := f.receipts()
	if len(receipts) != 1 {
		t.Fatalf("one command_id re-run under one model left %d receipts, want 1: %v", len(receipts), receiptModels(receipts))
	}
	for _, receipt := range receipts {
		if receipt.MemoryID != b {
			t.Fatalf("the surviving receipt is for memory %d, want the newer embed's memory %d", receipt.MemoryID, b)
		}
	}
}

func TestEmbedReceiptKeyTreatsLatestAsTheSameModel(t *testing.T) {
	writer := &seam.WriterStamp{Kind: seam.WriterKindHostAPI}
	if embeddingReceiptKey(writer, "c", "m") != embeddingReceiptKey(writer, "c", "m:latest") {
		t.Fatalf("keys differ for m and m:latest: %q vs %q", embeddingReceiptKey(writer, "c", "m"), embeddingReceiptKey(writer, "c", "m:latest"))
	}
	f := newReceiptKeyFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	f.embed("m", "c", id)
	f.embed("m:latest", "c", id)
	if got := len(f.receipts()); got != 1 {
		t.Fatalf("m then m:latest under one command_id left %d receipts, want 1", got)
	}
	// Different model, command or writer never collide, including a model or command
	// that contains the separator.
	other := &seam.WriterStamp{Kind: seam.WriterKindHostAPI, Principal: "p"}
	seen := map[string]string{}
	for _, c := range []struct {
		w            *seam.WriterStamp
		command, mod string
	}{{writer, "c", "m"}, {writer, "c", "n"}, {writer, "d", "m"}, {other, "c", "m"}, {nil, "c", "m"},
		{writer, "a:m", "b"}, {writer, "a", "m:b"}, {writer, "a:1:m", "b"}, {writer, "a", "1:m:b"}} {
		key := embeddingReceiptKey(c.w, c.command, c.mod)
		label := fmt.Sprintf("%v/%q/%q", c.w, c.command, c.mod)
		if prior, dup := seen[key]; dup {
			t.Fatalf("%s and %s share key %q", label, prior, key)
		}
		seen[key] = label
	}
}

// TestLegacyReceiptKeysStillFeedThePin: receipts written before the model joined
// the key (a bare command_id, a w1: writer key) are read by value, never by key.
func TestLegacyReceiptKeysStillFeedThePin(t *testing.T) {
	writer := &seam.WriterStamp{Kind: seam.WriterKindHostAPI}
	receipts := map[string]semanticEmbeddingReceipt{
		"cmd-bare":                      {CommandID: "cmd-bare", SavedAt: pinStamp(0), Profile: pinProfile("m", "d1", "scheme-v1", 384)},
		receiptKeyFor(writer, "cmd-w1"): {CommandID: "cmd-w1", SavedAt: pinStamp(time.Minute), Profile: pinProfile("n", "d2", "scheme-v1", 768)},
	}
	store := pinStore(map[string]*snapshotData{"fixture": pinSnapshot(nil, receipts)})
	if cohort, source := PinnedCohortFromStore(store, "m"); source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 384 {
		t.Fatalf("bare-key pin = %+v from %q, want 384 from the embed receipt", cohort, source)
	}
	if cohort, source := PinnedCohortFromStore(store, "n:latest"); source != PinnedCohortSourceEmbedReceipt || cohort.Dimensions != 768 {
		t.Fatalf("w1-key pin = %+v from %q, want 768 from the embed receipt", cohort, source)
	}
	// A new-form receipt for m, newer than the legacy one, wins by SavedAt as before.
	receipts[embeddingReceiptKey(writer, "cmd-new", "m")] = semanticEmbeddingReceipt{CommandID: "cmd-new", SavedAt: pinStamp(time.Hour), Profile: pinProfile("m", "d3", "scheme-v1", 1024)}
	if cohort, _ := PinnedCohortFromStore(store, "m"); cohort.Dimensions != 1024 {
		t.Fatalf("new-key pin = %+v, want the newer 1024-dimension receipt", cohort)
	}
	if kept, _, dropped := retainEmbeddingReceipts(receipts); dropped != 0 || len(kept) != 3 {
		t.Fatalf("retention over mixed key forms kept %d, dropped %d, want 3 and 0", len(kept), dropped)
	}
}

func receiptModels(receipts map[string]semanticEmbeddingReceipt) []string {
	out := make([]string, 0, len(receipts))
	for key, receipt := range receipts {
		out = append(out, fmt.Sprintf("%q=%s", key, receipt.Profile.Model))
	}
	return out
}
