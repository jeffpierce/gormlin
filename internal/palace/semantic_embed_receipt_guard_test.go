//go:build !palacescale

package palace

// semantic_embed_receipt_guard_test.go - Gormlin-native; nothing ported. The
// embedding receipt key (embeddingReceiptKey) carries the model, but a receipt
// written before it was keyed by a bare command_id, which is any string - so an
// old receipt for model m can sit at exactly the key a new embed under model n
// computes, and a disambiguated key is the ordinary key of another command id.
// embeddingReceiptSlot makes the write itself the guarantee: it replaces only
// the same logical receipt (writer, command id, canonical model), stores the new
// one under key+receiptCollisionSuffix+N otherwise, and the frame carries that key.

import (
	"context"
	"log/slog"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// guardLegacyKey is the reviewer's key: what embedding command c under model n
// computes for a host-api caller.
const guardLegacyKey = "e1:1:n:w1:13:kind:host-api:c"

func newGuardFixture(t *testing.T) (*receiptKeyFixture, string, *syncBuffer) {
	t.Helper()
	dir := t.TempDir()
	logs := &syncBuffer{}
	store, err := Open(context.Background(), dir, "main", slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug})))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	setCheckpointFloor(store, 1<<40)
	return &receiptKeyFixture{t: t, store: store, url: receiptKeyServer(t).URL}, dir, logs
}

// guardKey is the key an embed of command under model by this caller computes.
func guardKey(f *receiptKeyFixture, command, model string) string {
	writer := f.store.writerStamp(context.Background(), "EmbedMemory")
	return embeddingReceiptKey(&writer, command, model)
}

// seedLegacy commits a receipt under key with no writer, as an older build left it.
func (f *receiptKeyFixture) seedLegacy(key, command, model string, dims int, id int64) semanticEmbeddingReceipt {
	f.t.Helper()
	receipt := semanticEmbeddingReceipt{CommandID: command, Database: "main", MemoryID: id, SavedAt: pinStamp(0),
		Profile: seam.PalaceEmbeddingProfile{Model: model, InputScheme: embeddingInputScheme, Dimensions: dims, ConfigRevision: 1}}
	commitReceipt(f.t, f.store, key, receipt)
	return receipt
}

// reopenGuard opens a crash copy of dir (the snapshot plus whatever frames the
// journal still carries) and returns its receipts and the pins of m and n.
func reopenGuard(t *testing.T, dir string) (map[string]semanticEmbeddingReceipt, string) {
	t.Helper()
	reopened, err := Open(context.Background(), crashCopy(t, dir), "main", slog.New(slog.DiscardHandler))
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
	return engine.EmbeddingReceipts, guardPins(reopened)
}

func guardPins(store *Store) string {
	var b strings.Builder
	for _, model := range []string{"m", "n"} {
		cohort, source := PinnedCohortFromStore(store, model)
		b.WriteString(model + "=" + cohort.Model + "/" + string(rune('0'+cohort.Dimensions)) + "/" + source + " ")
	}
	return b.String()
}

func requireGuardKept(t *testing.T, where string, receipts map[string]semanticEmbeddingReceipt, legacy semanticEmbeddingReceipt, newKey string) {
	t.Helper()
	if got, ok := receipts[guardLegacyKey]; !ok || !reflect.DeepEqual(got, legacy) {
		t.Fatalf("%s: model m's receipt at %q = %+v (present=%v), want it unchanged: %+v", where, guardLegacyKey, got, ok, legacy)
	}
	if got, ok := receipts[newKey]; !ok || canonicalEmbeddingModel(got.Profile.Model) != "n" || got.Profile.Dimensions != 5 {
		t.Fatalf("%s: model n's receipt at %q = %+v (present=%v), want a 5-dimension n receipt: %v", where, newKey, got, ok, receiptModels(receipts))
	}
	if len(receipts) != 2 {
		t.Fatalf("%s: %d receipts, want 2: %v", where, len(receipts), receiptModels(receipts))
	}
}

// TestEmbedNeverReplacesAnotherModelsLegacyReceiptAtItsKey is the reviewer's
// case: m's only receipt sits under the bare command id that equals the key an
// embed of c under n computes.
func TestEmbedNeverReplacesAnotherModelsLegacyReceiptAtItsKey(t *testing.T) {
	f, dir, logs := newGuardFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	if got := guardKey(f, "c", "n"); got != guardLegacyKey {
		t.Fatalf("the key an embed of c under n computes is %q, the reviewer's case needs %q", got, guardLegacyKey)
	}
	legacy := f.seedLegacy(guardLegacyKey, guardLegacyKey, "m", 3, id)
	if pin, source := PinnedCohortFromStore(f.store, "m"); source != PinnedCohortSourceEmbedReceipt || pin.Dimensions != 3 {
		t.Fatalf("m's pin before the embed = %+v from %q, want 3 dimensions from the embed receipt", pin, source)
	}

	f.embed("n", "c", id)
	newKey := guardLegacyKey + receiptCollisionSuffix + "1"
	requireGuardKept(t, "after the embed", f.receipts(), legacy, newKey)
	wantPins := guardPins(f.store)
	if pin, source := PinnedCohortFromStore(f.store, "m"); source != PinnedCohortSourceEmbedReceipt || pin.Dimensions != 3 {
		t.Fatalf("m's pin after n embedded c = %+v from %q, want 3 dimensions from the embed receipt (it fell back)", pin, source)
	}
	if pin, source := PinnedCohortFromStore(f.store, "n"); source != PinnedCohortSourceEmbedReceipt || pin.Dimensions != 5 {
		t.Fatalf("n's pin = %+v from %q, want 5 dimensions from the embed receipt", pin, source)
	}
	for _, want := range []string{"level=DEBUG", "receipt_key=" + guardLegacyKey, "stored_key=" + guardLegacyKey + receiptCollisionSuffix + "1",
		"reason=other_model", "existing_model=m", "new_model=n", "cause=receipt_key_held_by_another_receipt"} {
		if !strings.Contains(logs.String(), want) {
			t.Fatalf("the debug line lacks %q:\n%s", want, logs.String())
		}
	}

	// WAL replay: the state frame carried the key actually written.
	replayed, pins := reopenGuard(t, dir)
	requireGuardKept(t, "after a WAL replay", replayed, legacy, newKey)
	if pins != wantPins {
		t.Fatalf("pins after a WAL replay %s, want %s", pins, wantPins)
	}

	// A checkpoint that trims: receiptDebugTail newer receipts of a third model push
	// everything else out except each model's pinned receipt, which are m's and n's.
	for i := 0; i < receiptDebugTail+4; i++ {
		f.embed("p", "p-"+string(rune('a'+i%26))+string(rune('a'+i/26)), id)
	}
	setCheckpointFloor(f.store, 1)
	engineTestSave(t, f.store, "next", "next", "an append past the floor starts a checkpoint")
	f.store.ckpt.wg.Wait()
	setCheckpointFloor(f.store, 1<<40)
	if !strings.Contains(logs.String(), "palace checkpoint trimmed embedding receipts") {
		t.Fatalf("no checkpoint trimmed:\n%s", checkpointLines(logs.String()))
	}
	disk := diskSnapshot(t, dir).EmbeddingReceipts
	if disk[guardLegacyKey].Profile.Model != "m" || disk[newKey].Profile.Model != "n" {
		t.Fatalf("the trimmed snapshot lost a pinned receipt: %v", receiptModels(disk))
	}
	if pins := guardPins(f.store); pins != wantPins {
		t.Fatalf("pins after the trim %s, want %s", pins, wantPins)
	}
	reopened, pins := reopenGuard(t, dir)
	if reopened[guardLegacyKey].Profile.Model != "m" || reopened[newKey].Profile.Model != "n" || pins != wantPins {
		t.Fatalf("after the trim and a reopen: %v pins %s, want %s", receiptModels(reopened), pins, wantPins)
	}
}

// TestEmbedReplacesOnlyItsOwnReceipt: a slot is replaced only by the same
// logical receipt. A legacy receipt of the same canonical model at the key is
// another writer's and is kept; the same command under the same canonical model
// (n:latest, then n) replaces its own receipt in place; and a re-run after a
// collision replaces its own disambiguated receipt instead of adding another.
func TestEmbedReplacesOnlyItsOwnReceipt(t *testing.T) {
	f, _, logs := newGuardFixture(t)
	a := engineTestSave(t, f.store, "save-a", "alpha", "alpha body")
	b := engineTestSave(t, f.store, "save-b", "beta", "beta body")
	legacy := f.seedLegacy(guardLegacyKey, guardLegacyKey, "n:latest", 5, a)
	f.embed("n", "c", b)
	receipts, first := f.receipts(), guardLegacyKey+receiptCollisionSuffix+"1"
	if len(receipts) != 2 || !reflect.DeepEqual(receipts[guardLegacyKey], legacy) || receipts[first].MemoryID != b || receipts[first].Writer == nil {
		t.Fatalf("an embed at a same-model legacy receipt's key left %v, want the legacy kept and memory %d's at %q", receiptModels(receipts), b, first)
	}
	if !strings.Contains(logs.String(), "reason=other_writer") {
		t.Fatalf("the debug line does not name other_writer:\n%s", logs.String())
	}

	h, _, hlogs := newGuardFixture(t)
	id := engineTestSave(t, h.store, "save", "alpha", "alpha body")
	h.embed("n:latest", "c", id)
	before := h.receipts()[guardLegacyKey]
	time.Sleep(2 * time.Millisecond)
	h.embed("n", "c", id)
	if got := h.receipts(); len(got) != 1 || got[guardLegacyKey].SavedAt == before.SavedAt || canonicalEmbeddingModel(got[guardLegacyKey].Profile.Model) != "n" {
		t.Fatalf("a same-command same-model re-run left %v, want its receipt replaced in place", receiptModels(got))
	}
	if strings.Contains(hlogs.String(), "disambiguated") {
		t.Fatalf("a same-receipt replacement logged a collision:\n%s", hlogs.String())
	}

	// After a real collision a re-run under n finds its own slot.
	g, _, _ := newGuardFixture(t)
	id = engineTestSave(t, g.store, "save", "alpha", "alpha body")
	g.seedLegacy(guardLegacyKey, guardLegacyKey, "m", 3, id)
	g.embed("n", "c", id)
	time.Sleep(2 * time.Millisecond)
	g.embed("n", "c", id)
	if got := g.receipts(); len(got) != 2 || got[guardLegacyKey+receiptCollisionSuffix+"1"].Profile.Model != "n" || got[guardLegacyKey].Profile.Model != "m" {
		t.Fatalf("a re-run after a collision left %v, want m at the key and n at #1 only", receiptModels(got))
	}
}

// TestEmbedSuccessiveCollisionsGetDistinctKeys: collisions at one key walk the
// counter (holders at the key and at #1 put the receipt at #2), and collisions for
// two commands never share a slot.
func TestEmbedSuccessiveCollisionsGetDistinctKeys(t *testing.T) {
	f, dir, _ := newGuardFixture(t)
	id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
	f.seedLegacy(guardLegacyKey, guardLegacyKey, "m", 3, id)
	first := guardLegacyKey + receiptCollisionSuffix + "1"
	f.seedLegacy(first, first, "q", 3, id) // a bare command id that happens to spell the first slot
	f.embed("n", "c", id)
	second := guardLegacyKey + receiptCollisionSuffix + "2"
	receipts := f.receipts()
	if len(receipts) != 3 || receipts[guardLegacyKey].Profile.Model != "m" || receipts[first].Profile.Model != "q" || receipts[second].Profile.Model != "n" {
		t.Fatalf("two collisions at one key left %v, want m at the key, q at #1, n at #2", receiptModels(receipts))
	}

	// Another command whose key a legacy receipt also holds gets its own slot.
	otherKey := guardKey(f, "d", "n")
	f.seedLegacy(otherKey, otherKey, "m", 3, id)
	f.embed("n", "d", id)
	receipts = f.receipts()
	otherSlot := otherKey + receiptCollisionSuffix + "1"
	if len(receipts) != 5 || receipts[otherSlot].Profile.Model != "n" || otherSlot == first || otherSlot == second {
		t.Fatalf("a collision for command d left %v, want n at %q", receiptModels(receipts), otherSlot)
	}
	reopened, _ := reopenGuard(t, dir)
	if !reflect.DeepEqual(reopened, receipts) {
		t.Fatalf("a WAL replay holds %v, want %v", receiptModels(reopened), receiptModels(receipts))
	}
}

// TestEmbedAliasedKeyNeverReplacesAnotherCommand is the review's case: c,
// disambiguated to key#model-collision:1, sits at exactly the ordinary key of the
// command "c#model-collision:1" under the same writer and model n. In either
// order the two commands keep a receipt each beside m's, and a re-run of c
// replaces only c's own.
func TestEmbedAliasedKeyNeverReplacesAnotherCommand(t *testing.T) {
	const alias = "c" + receiptCollisionSuffix + "1"
	first := guardLegacyKey + receiptCollisionSuffix + "1"
	for _, tc := range []struct{ order, cSlot, aliasSlot, reason string }{
		{"c_then_alias", first, first + receiptCollisionSuffix + "1", "reason=other_command"},
		{"alias_then_c", guardLegacyKey + receiptCollisionSuffix + "2", first, "reason=other_model"},
	} {
		t.Run(tc.order, func(t *testing.T) {
			f, dir, logs := newGuardFixture(t)
			id := engineTestSave(t, f.store, "save", "alpha", "alpha body")
			if got := guardKey(f, alias, "n"); got != first {
				t.Fatalf("the ordinary key of %q under n is %q, the review's case needs %q", alias, got, first)
			}
			legacy := f.seedLegacy(guardLegacyKey, guardLegacyKey, "m", 3, id)
			commands := []string{"c", alias}
			if tc.order == "alias_then_c" {
				commands = []string{alias, "c"}
			}
			for _, command := range commands {
				f.embed("n", command, id)
				time.Sleep(2 * time.Millisecond)
			}
			receipts := f.receipts()
			requireAliasKept(t, "after both embeds", receipts, legacy, tc.cSlot, tc.aliasSlot, alias)
			wantPins := guardPins(f.store)
			if wantPins != "m=m/3/"+PinnedCohortSourceEmbedReceipt+" n=n/5/"+PinnedCohortSourceEmbedReceipt+" " {
				t.Fatalf("pins after both embeds %s, want m and n each pinned by an embed receipt", wantPins)
			}
			if !strings.Contains(logs.String(), tc.reason) {
				t.Fatalf("no debug line names %q:\n%s", tc.reason, logs.String())
			}

			// A re-run of c lands in c's own slot; the alias's receipt is untouched.
			beforeC, beforeAlias := receipts[tc.cSlot], receipts[tc.aliasSlot]
			f.embed("n", "c", id)
			receipts = f.receipts()
			requireAliasKept(t, "after re-running c", receipts, legacy, tc.cSlot, tc.aliasSlot, alias)
			if receipts[tc.cSlot].SavedAt == beforeC.SavedAt || !reflect.DeepEqual(receipts[tc.aliasSlot], beforeAlias) {
				t.Fatalf("the re-run of c did not replace c's own receipt only: c %s -> %s, alias changed=%v",
					beforeC.SavedAt, receipts[tc.cSlot].SavedAt, !reflect.DeepEqual(receipts[tc.aliasSlot], beforeAlias))
			}
			if pins := guardPins(f.store); pins != wantPins {
				t.Fatalf("pins after re-running c %s, want %s", pins, wantPins)
			}
			reopened, pins := reopenGuard(t, dir)
			if !reflect.DeepEqual(reopened, receipts) || pins != wantPins {
				t.Fatalf("a WAL replay holds %v pins %s, want %v pins %s", receiptModels(reopened), pins, receiptModels(receipts), wantPins)
			}
		})
	}
}

func requireAliasKept(t *testing.T, where string, receipts map[string]semanticEmbeddingReceipt, legacy semanticEmbeddingReceipt, cSlot, aliasSlot, alias string) {
	t.Helper()
	if len(receipts) != 3 || !reflect.DeepEqual(receipts[guardLegacyKey], legacy) ||
		receipts[cSlot].CommandID != "c" || receipts[aliasSlot].CommandID != alias ||
		receipts[cSlot].Profile.Model != "n" || receipts[aliasSlot].Profile.Model != "n" {
		t.Fatalf("%s: %d receipts %v, want 3: m's legacy at the key, c at %q, %q at %q", where, len(receipts), receiptModels(receipts), cSlot, alias, aliasSlot)
	}
}
