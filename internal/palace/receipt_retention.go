package palace

// receipt_retention.go - Gormlin-native; nothing ported. Pure retention rule for a
// snapshot's embedding receipts (snapshotData.EmbeddingReceipts), so the map every
// embed commit copies stops growing without bound.

import (
	"sort"
	"time"
)

// receiptDebugTail is how many of the newest receipts are kept regardless of
// whether anything selects them: the per-embed audit lives in the INFO
// "palace semantic embed" log lines, and this tail is only a debugging aid.
const receiptDebugTail = 64

// retainEmbeddingReceipts returns the receipts to KEEP out of one engine's
// receipts, and how many it kept and dropped.
//
// RULE. Keep (1) for every model present - grouped by canonicalEmbeddingModel, so
// "m" and "m:latest" are one model - the one receipt PinnedCohortFromStore would
// select for it, chosen by calling the same consider/better ordering (a complete
// profile; newest SavedAt, an unparseable SavedAt counting as the zero time; the
// greater map key on a tie), and (2) the newest receiptDebugTail receipts overall
// by that same (SavedAt, key) ordering. Drop the rest.
//
// WHY. Nothing looks a receipt up by command_id; the only selective reader is
// PinnedCohortFromStore, which folds the engines' receipts into one newest-per-model
// winner. The global winner for a model is the winner of some single engine, so
// keeping each engine's per-model winner leaves that selection unchanged, while
// every other receipt is dead weight copied on each embed commit. A receipt's
// key is the writer, command_id and canonical model (embeddingReceiptKey), so an
// embed under another model never replaces this model's pinned receipt; keys
// written before the model joined the key are opaque to every reader here.
//
// SAFETY. The input may be a published engine's map: it is never written. A new
// map is built only when something is dropped; an input already within the rule
// (including nil and empty) is returned as the SAME map with dropped == 0, so
// copy-on-write sharing survives. The result is itself within the rule, so the
// function is idempotent.
func retainEmbeddingReceipts(receipts map[string]semanticEmbeddingReceipt) (kept map[string]semanticEmbeddingReceipt, keptN, droppedN int) {
	if len(receipts) == 0 {
		return receipts, 0, 0
	}
	keep := make(map[string]struct{}, receiptDebugTail+4)
	winners := map[string]*pinnedCohortCandidate{}
	ordered := make([]pinnedCohortCandidate, 0, len(receipts))
	for key, receipt := range receipts {
		model := canonicalEmbeddingModel(receipt.Profile.Model)
		best := winners[model]
		if best == nil {
			best = &pinnedCohortCandidate{}
			winners[model] = best
		}
		consider(best, receipt.Profile, model, key, receipt.SavedAt)
		ordered = append(ordered, receiptOrderCandidate(key, receipt.SavedAt))
	}
	for _, best := range winners {
		if best.found {
			keep[best.key] = struct{}{}
		}
	}
	// newest first: j.better(i) means i is the later (time, key).
	sort.Slice(ordered, func(i, j int) bool { return ordered[j].better(ordered[i]) })
	for i := 0; i < len(ordered) && i < receiptDebugTail; i++ {
		keep[ordered[i].key] = struct{}{}
	}
	if len(keep) >= len(receipts) {
		return receipts, len(receipts), 0
	}
	out := make(map[string]semanticEmbeddingReceipt, len(keep))
	for key := range keep {
		out[key] = receipts[key]
	}
	return out, len(out), len(receipts) - len(out)
}

// receiptOrderCandidate puts a receipt on the (time, key) ordering that
// pinnedCohortCandidate.better defines, so the debug tail uses no second ordering.
func receiptOrderCandidate(key, savedAt string) pinnedCohortCandidate {
	probe := pinnedCohortCandidate{key: key, found: true}
	if parsed, err := time.Parse(time.RFC3339Nano, savedAt); err == nil {
		probe.at = parsed
	}
	return probe
}
