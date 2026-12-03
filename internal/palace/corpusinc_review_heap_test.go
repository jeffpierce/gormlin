//go:build !palacescale

package palace

// corpusinc_review_heap_test.go — corpusinc_review (gormlin_bugs:580): what
// a retained corpus really keeps alive, measured as live heap after GC, next
// to what the byte budget counts for it (recallCorpusHeld.bytes). 1,500
// active and 30 archived memories of GORMLIN_CR_HEAP_WORDS words (default
// 300, ~2.4 KB; the scale harness's rows are 1-2 KB).
//
// A: 150 derivations that keep rewriting the same 10 memories must keep
// about one corpus alive (a chain that retained the corpora it was derived
// through would grow by one corpus per derivation).
// B: a corpus now holds the published engine it was built from
// (recallCorpus.source). A slot not used again keeps that engine, and every
// memory of that generation, alive; the budget does not count it.
// C: at the overlay limit (memories/8 re-indexed documents), the FieldStats
// overlay's live heap next to its overlayBytes() estimate.

import (
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func crLiveHeap() int64 {
	var m runtime.MemStats
	for range 3 {
		runtime.GC()
	}
	runtime.ReadMemStats(&m)
	return int64(m.HeapAlloc)
}

func mbOf(n int64) float64 { return float64(n) / (1 << 20) }

// crBig is prose nothing is learned from.
func (w *crWorld) crBig() string {
	parts := make([]string, crEnvInt("GORMLIN_CR_HEAP_WORDS", 300))
	for i := range parts {
		parts[i] = crVocab[w.r.IntN(len(crVocab))]
	}
	return strings.Join(parts, " ")
}

func (w *crWorld) crSaveBig(id int64, archived bool) {
	receipt, err := w.mutate("main", seam.PalaceMemoryMutation{Action: "save", Memory: seam.PalaceMemory{ID: id, MemoryType: "note",
		Subject: crVocab[w.r.IntN(len(crVocab))], Content: w.crBig(), Archived: archived}})
	if err != nil {
		w.t.Fatal(err)
	}
	if id == 0 {
		w.ids["main"] = append(w.ids["main"], receipt.Memory.ID)
	}
}

func (w *crWorld) crRecallMode(mode seam.RecallOptions) {
	opts := mode
	opts.Query, opts.Limit = "charizard kanto", 10
	vector, profile, err := NewStoreRecallEmbedder(w.store).EmbedRecallQuery(w.ctx, opts.Query)
	if err != nil {
		w.t.Fatal(err)
	}
	views, err := w.store.AcquireViews(w.ctx, []string{"main"})
	if err != nil {
		w.t.Fatal(err)
	}
	defer views.Release()
	if _, err := w.svc.recallOnViews(w.ctx, views, []string{"main"}, opts, vector, profile); err != nil {
		w.t.Fatal(err)
	}
}

// crReplace swaps every retained corpus for edit(copy) (nil drops the slot)
// and returns the live heap after.
func (w *crWorld) crReplace(keep func(recallCorpusSlot) bool, edit func(*recallCorpus) *recallCorpus) int64 {
	w.svc.corpora.mu.Lock()
	for slot, h := range w.svc.corpora.slots {
		if !keep(slot) {
			continue
		}
		c := *h.corpus
		if h.corpus = edit(&c); h.corpus == nil {
			delete(w.svc.corpora.slots, slot)
			continue
		}
		w.svc.corpora.slots[slot] = h
	}
	w.svc.corpora.mu.Unlock()
	return crLiveHeap()
}

func (w *crWorld) crAccounted(keep func(recallCorpusSlot) bool) (bytes, statsOverlay int64, overlaid int) {
	w.svc.corpora.mu.Lock()
	defer w.svc.corpora.mu.Unlock()
	for slot, h := range w.svc.corpora.slots {
		if keep(slot) {
			bytes, statsOverlay, overlaid = bytes+h.bytes, statsOverlay+h.corpus.stats.overlayBytes(), overlaid+h.corpus.stats.overlaid()
		}
	}
	return
}

func newCRHeapWorld(t *testing.T, floor int) *crWorld {
	w := newCRWorld(t, 31337, floor, false)
	for range 1500 {
		w.crSaveBig(0, false)
	}
	for range 30 {
		w.crSaveBig(0, true)
	}
	return w
}

var crAnySlot = func(recallCorpusSlot) bool { return true }

func TestCorpusincReviewRetainedHeap(t *testing.T) {
	if os.Getenv("GORMLIN_CR_HEAP") != "1" {
		t.Skip("heap measurement (half a minute of saves): set GORMLIN_CR_HEAP=1")
	}
	active, archived := crModes[0], crModes[2]
	drop := func(*recallCorpus) *recallCorpus { return nil }

	t.Run("A_a_derivation_chain_keeps_one_corpus", func(t *testing.T) {
		w := newCRHeapWorld(t, 100000)
		w.crRecallMode(active)
		accountedFresh, _, _ := w.crAccounted(crAnySlot)
		withFresh := crLiveHeap()
		for i := range 150 {
			w.crSaveBig(w.ids["main"][i%10], false)
			w.crRecallMode(active)
		}
		counts, _ := w.log.snapshot()
		accounted, _, overlaid := w.crAccounted(crAnySlot)
		withDerived := crLiveHeap()
		none := w.crReplace(crAnySlot, drop)
		t.Logf("derived %d rebuilt %d; first build keeps %.1f MB live (accounted %.1f MB); after 150 derivations over 10 memories "+
			"(overlay %d docs) the corpus keeps %.1f MB live (accounted %.1f MB)", counts["recall corpus derived"], counts["recall corpus rebuilt"],
			mbOf(withFresh-none), mbOf(accountedFresh), overlaid, mbOf(withDerived-none), mbOf(accounted))
		if withDerived-none > (withFresh-none)+(8<<20) {
			t.Errorf("150 derivations grew the retained heap from %.1f to %.1f MB: older corpora are kept", mbOf(withFresh-none), mbOf(withDerived-none))
		}
	})

	t.Run("B_a_stale_slot_pins_its_engine", func(t *testing.T) {
		w := newCRHeapWorld(t, 0)
		w.crRecallMode(archived)
		w.crRecallMode(active)
		for _, id := range w.ids["main"][:1500] {
			w.crSaveBig(id, false)
		}
		w.crRecallMode(active) // 1,500 changed: rebuilt (delta_too_large), so nothing else holds the old texts
		isStale := func(s recallCorpusSlot) bool { return s.archive == string(archived.Archive) }
		accounted, _, _ := w.crAccounted(isStale)
		withEngine := crLiveHeap()
		withoutEngine := w.crReplace(isStale, func(c *recallCorpus) *recallCorpus { c.source = nil; return c })
		withoutSlot := w.crReplace(isStale, drop)
		counts, _ := w.log.snapshot()
		t.Logf("rebuilt %v; the stale archive=archived slot (30 memories) is accounted %.2f MB and keeps %.1f MB live; "+
			"%.1f MB of that is the engine it pins (the 1,500 superseded active memories), which the budget does not count",
			counts["recall corpus rebuilt cause=delta_too_large"], mbOf(accounted), mbOf(withEngine-withoutSlot), mbOf(withEngine-withoutEngine))
	})

	t.Run("C_the_overlay_at_its_limit", func(t *testing.T) {
		w := newCRHeapWorld(t, 0) // limit max(64, 1530/8) = 191
		w.crRecallMode(active)
		baseStats := w.crReplace(crAnySlot, func(c *recallCorpus) *recallCorpus { return c })
		for i := range 185 {
			w.crSaveBig(w.ids["main"][i], false)
			w.crRecallMode(active)
		}
		accounted, overlayBytes, overlaid := w.crAccounted(crAnySlot)
		h0 := crLiveHeap()
		h1 := w.crReplace(crAnySlot, func(c *recallCorpus) *recallCorpus { c.stats = nil; return c })
		h2 := w.crReplace(crAnySlot, drop)
		counts, _ := w.log.snapshot()
		t.Logf("derived %d rebuilt %d; overlay %d docs: the FieldStats keeps %.1f MB live, its overlayBytes() says %.2f MB; "+
			"the corpus keeps %.1f MB live, accounted %.1f MB (first build's heap %.1f MB)", counts["recall corpus derived"],
			counts["recall corpus rebuilt"], overlaid, mbOf(h0-h1), mbOf(overlayBytes), mbOf(h0-h2), mbOf(accounted), mbOf(baseStats-h2))
	})
}
