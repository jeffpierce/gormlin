//go:build !palacescale

package palace

// semantic_embed_receipt_log_test.go - Gormlin-native; nothing ported. The
// receipt-slot DEBUG lines say what the embed did to the chain ("receipt
// replaced", "receipt stored"), so they print only once the state frame is
// durable (jeff:215: Debug is "this happened"); an embed whose save failed
// leaves one record, its failure line.

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"reflect"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/diag"
	"github.com/jeffpierce/gormlin/internal/seam"
)

var receiptSlotCauses = []string{"own_slot_past_free_slot", "receipt_duplicated_in_key_chain", "receipt_key_held_by_another_receipt"}

// seedChainWithCopies leaves c's chain with m's legacy receipt at the key, a
// hole at #1, and c's own receipt under n at #2 and #5: one embed of c under n
// then replaces #2 (own_slot_past_free_slot), sees #5 (receipt_duplicated_in_key_chain)
// and finds the key held by m (receipt_key_held_by_another_receipt).
func seedChainWithCopies(t *testing.T, f *receiptKeyFixture, id int64) (map[string]semanticEmbeddingReceipt, string) {
	t.Helper()
	writer := f.store.writerStamp(context.Background(), "EmbedMemory")
	at := func(n string) string { return guardLegacyKey + receiptCollisionSuffix + n }
	f.seedLegacy(guardLegacyKey, guardLegacyKey, "m", 3, id)
	own := semanticEmbeddingReceipt{CommandID: "c", Database: "main", MemoryID: id, SavedAt: pinStamp(0), Writer: &writer,
		Profile: seam.PalaceEmbeddingProfile{Model: "n", InputScheme: embeddingInputScheme, Dimensions: 5, ConfigRevision: 1}}
	commitReceipt(t, f.store, at("2"), own)
	commitReceipt(t, f.store, at("5"), own)
	return f.receipts(), at("2")
}

func configureGuardEmbed(f *receiptKeyFixture) {
	f.rev++
	f.store.ConfigureEmbedding(EmbeddingConfig{Revision: f.rev, OllamaURL: f.url, Model: "n", TimeoutSeconds: 10})
}

func countLines(logs, sub string) (n int) {
	for _, line := range strings.Split(logs, "\n") {
		if strings.Contains(line, sub) {
			n++
		}
	}
	return n
}

// TestReceiptSlotLinesPrintOnceAfterTheSave: each of the three lines prints
// exactly once, after the embed's "applied" line (which is written only after
// saveStateLocked succeeded), with its keys.
func TestReceiptSlotLinesPrintOnceAfterTheSave(t *testing.T) {
	f, _, logs := newGuardFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	_, own := seedChainWithCopies(t, f, id)
	at := func(n string) string { return guardLegacyKey + receiptCollisionSuffix + n }
	f.embed("n", "c", id)

	out := logs.String()
	applied := strings.Index(out, `msg="palace semantic embed" module=palace receipt=true action=embed command_id=c`)
	if applied < 0 || !strings.Contains(out[applied:], "outcome=applied") {
		t.Fatalf("no applied line:\n%s", out)
	}
	keys := map[string][]string{
		"own_slot_past_free_slot":             {"stored_key=" + own, "free_key=" + at("1"), "receipt_key=" + guardLegacyKey},
		"receipt_duplicated_in_key_chain":     {"stored_key=" + own, "other_copies=1", "other_keys=[" + at("5") + "]"},
		"receipt_key_held_by_another_receipt": {"stored_key=" + own, "reason=other_model", "existing_model=m", "new_model=n", "level=DEBUG"},
	}
	for _, cause := range receiptSlotCauses {
		if n := countLines(out, "cause="+cause); n != 1 {
			t.Fatalf("cause=%s printed %d times, want once:\n%s", cause, n, out)
		}
		at := strings.Index(out, "cause="+cause)
		if at < applied {
			t.Fatalf("cause=%s printed before the save succeeded (applied line at %d, this at %d)", cause, applied, at)
		}
		line := out[strings.LastIndex(out[:at], "\n")+1:]
		line = line[:strings.Index(line+"\n", "\n")]
		for _, want := range keys[cause] {
			if !strings.Contains(line, want) {
				t.Fatalf("the %s line lacks %q: %s", cause, want, line)
			}
		}
	}
}

// TestFailedEmbedSaveLogsNoReceiptSlotLines: the same embed with its frame cut
// short at the journal. None of the three lines print, the embed returns its
// typed failure, the failure line names the slot it tried, and a reopen holds
// the receipts exactly as they were.
func TestFailedEmbedSaveLogsNoReceiptSlotLines(t *testing.T) {
	f, dir, logs := newGuardFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	before, own := seedChainWithCopies(t, f, id)
	configureGuardEmbed(f)
	f.store.mu.Lock()
	f.store.ckpt.appendFault = func(_, action string, appended []byte) []byte {
		if action == frameKindEmbed {
			return appended[:len(appended)/2]
		}
		return nil
	}
	f.store.mu.Unlock()
	_, err := f.store.EmbedMemory(context.Background(), seam.PalaceEmbedRequest{CommandID: "c", Database: "main", MemoryID: id})
	f.store.mu.Lock()
	f.store.ckpt.appendFault = nil
	f.store.mu.Unlock()

	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodeCommitConflict || typed.UnderlyingCause.Type != "snapshot_save_failed" {
		t.Fatalf("embed error = %v, want the typed commit_conflict / snapshot_save_failed", err)
	}
	out := logs.String()
	for _, cause := range receiptSlotCauses {
		if n := countLines(out, "cause="+cause); n != 0 {
			t.Fatalf("cause=%s printed %d times for an embed that was not saved:\n%s", cause, n, out)
		}
	}
	var failure string
	for _, line := range strings.Split(out, "\n") {
		if strings.Contains(line, `msg="palace semantic embed"`) && strings.Contains(line, "outcome=failed") && strings.Contains(line, "command_id=c") {
			failure = line
		}
	}
	if !strings.Contains(failure, "cause=snapshot_save_failed") || !strings.Contains(failure, "stored_key="+own) {
		t.Fatalf("the failure line lacks cause=snapshot_save_failed or stored_key=%s: %q", own, failure)
	}
	replayed, _ := reopenGuard(t, dir)
	if !reflect.DeepEqual(replayed, before) {
		t.Fatalf("a reopen holds %v, want the receipts as they were %v", receiptModels(replayed), receiptModels(before))
	}
}

// TestReceiptSlotOtherKeysBuiltOnlyWithPalaceDebug: c's chain holds c at
// #2..#5 and m at the key. The logger is boot's, internal/diag's Handler, whose
// Enabled is true at every level (it filters by module in Handle). With
// browser DEBUG on and palace DEBUG off the choice counts the three other
// copies but builds no key list (own.other stays nil, so there is nothing to
// sort) and no line prints; with palace DEBUG on it collects them, and the
// printed other_keys is sorted. A handler without ModuleEnabled is asked
// Enabled. Either way the slot chosen is the same lowest own copy.
func TestReceiptSlotOtherKeysBuiltOnlyWithPalaceDebug(t *testing.T) {
	diagLog := func(modules ...string) func(*syncBuffer) *slog.Logger {
		return func(logs *syncBuffer) *slog.Logger {
			handler := diag.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			handler.SetModules(modules)
			return slog.New(handler)
		}
	}
	textLog := func(level slog.Level) func(*syncBuffer) *slog.Logger {
		return func(logs *syncBuffer) *slog.Logger {
			return slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: level}))
		}
	}
	var slot string
	probe := func(newLog func(*syncBuffer) *slog.Logger) (receiptSlotChoice, string, []string) {
		logs := &syncBuffer{}
		store := &Store{log: newLog(logs)}
		writer := (&Store{}).writerStamp(context.Background(), "EmbedMemory") // a logger-less Store: the stamp's own WARN stays out of logs
		c := semanticEmbeddingReceipt{CommandID: "c", Database: "main", Writer: &writer}
		c.Profile.Model = "n"
		m := c
		m.Profile.Model = "m"
		key := embeddingReceiptKey(&writer, "c", "n")
		at := func(n string) string { return key + receiptCollisionSuffix + n }
		choice := store.chooseReceiptSlot(map[string]semanticEmbeddingReceipt{key: m, at("5"): c, at("2"): c, at("4"): c, at("3"): c}, key, c)
		if logs.String() != "" {
			t.Fatalf("choosing a slot logged before any save: %s", logs.String())
		}
		store.logReceiptSlotChoice(choice)
		return choice, logs.String(), []string{at("3"), at("4"), at("5")}
	}
	for _, tc := range []struct {
		name    string
		newLog  func(*syncBuffer) *slog.Logger
		collect bool
	}{
		{"diag handler, browser DEBUG on, palace DEBUG off", diagLog("browser"), false},
		{"diag handler, palace DEBUG on", diagLog("browser", "palace"), true},
		{"text handler at INFO", textLog(slog.LevelInfo), false},
		{"text handler at DEBUG", textLog(slog.LevelDebug), true},
	} {
		for i := 0; i < 20; i++ { // map order is random; a sort must not be what makes the list ordered by luck
			got, out, sorted := probe(tc.newLog)
			if slot == "" {
				slot = got.slot
			}
			if got.own.others != 3 || got.slot != slot {
				t.Fatalf("%s: others=%d slot=%q, want 3 counted and slot %q", tc.name, got.own.others, got.slot, slot)
			}
			if !tc.collect {
				if got.own.other != nil || out != "" {
					t.Fatalf("%s: other=%v log=%q, want no key list and no line", tc.name, got.own.other, out)
				}
				continue
			}
			if !reflect.DeepEqual(got.own.other, sorted) || !strings.Contains(out, "other_copies=3") || !strings.Contains(out, fmt.Sprint(sorted)) {
				t.Fatalf("%s: other_keys %v, want sorted %v and logged:\n%s", tc.name, got.own.other, sorted, out)
			}
		}
	}
	var none *Store
	if got := none.chooseReceiptSlot(nil, "k", semanticEmbeddingReceipt{}); got.slot != "k" {
		t.Fatalf("a nil Store chose %q, want the free key itself", got.slot)
	}
}
