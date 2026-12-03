package palace

// journal_checkpoint_trim.go - an off-lock checkpoint drops old embedding
// receipts (Jeff, 2026-12-02: "Trim the old receipts").
//
// Receipts were never deleted, so every embed commit copied a map that grew by
// one per embed (engine_cow.go copies each map a commit writes). A state frame
// cannot carry a removal (buildStateDelta answers receipt_set_changed), and an
// earlier build replaying a frame would ignore a removal field, so receipts are
// trimmed only here, when an off-lock checkpoint (wal_size, and close through
// store_close_checkpoint.go) encodes a new snapshot. The format is unchanged:
// the snapshot just holds fewer receipts. retainEmbeddingReceipts
// (receipt_retention.go) decides which.
//
// The checkpoint encodes T, the engine it captured with its receipts trimmed.
// After the swap the journal is T's sequence plus the frames carried from the
// encode, so a reopen builds T with those frames replayed, and the engine
// published at the swap must be exactly that. Replay writes receipts only from
// a state frame's Delta.Receipts (applyStateDelta) and never reads them, so the
// carried frames and the trim commute: the engine published at the swap (the
// captured engine plus those frames, each commit having published what its
// frame replays) differs from T plus the frames only in its receipts, and those
// are T's receipts with each carried frame's receipts set in order.
// publishAfter builds exactly that, copying nothing but the kept receipts.
//
// What PinnedCohortFromStore selects does not always commute with the trim. A
// new receipt's key is the writer, command_id and canonical model
// (embeddingReceiptKey), so a carried embed under another model never replaces a
// model's pin. A carried receipt that does hold a pinned key still can: one a
// build before the model joined the key wrote (receiptKeyFor, or a bare
// command_id), or the same model's receipt with an older SavedAt (the clock
// stepped back). Untrimmed, the pin's model falls back to an older receipt;
// trimmed, it may have none. pinClash finds that case at the swap, which is then
// abandoned, and the next checkpoint trims from the receipts as they are then.

import (
	"maps"
	"time"
)

// checkpointTrim is an off-lock checkpoint's receipt trim. snap is the engine
// it encodes: the captured engine itself when nothing is dropped.
type checkpointTrim struct {
	snap          *snapshotData
	kept, dropped int
	took          time.Duration
	// pins is each model's pinned receipt in snap, by receipt key; set only
	// when the trim dropped something.
	pins map[string]pinnedCohortCandidate
}

// trimCheckpointEngine runs off the lock on the captured engine, which is
// published and so never written: the trimmed engine is a shallow copy with
// its own receipt map.
func trimCheckpointEngine(captured *snapshotData) checkpointTrim {
	started := time.Now()
	receipts, kept, dropped := retainEmbeddingReceipts(captured.EmbeddingReceipts)
	if dropped == 0 {
		return checkpointTrim{snap: captured, kept: kept, took: time.Since(started)}
	}
	trimmed := *captured
	trimmed.EmbeddingReceipts = receipts
	pins := map[string]pinnedCohortCandidate{}
	for _, pin := range receiptWinners(receipts) {
		pins[pin.key] = pin
	}
	return checkpointTrim{snap: &trimmed, kept: kept, dropped: dropped, took: time.Since(started), pins: pins}
}

// receiptWinners is, per model (canonical spelling), the receipt
// PinnedCohortFromStore would select from receipts, by the same consider
// ordering retainEmbeddingReceipts keeps by.
func receiptWinners(receipts map[string]semanticEmbeddingReceipt) map[string]pinnedCohortCandidate {
	winners := map[string]pinnedCohortCandidate{}
	for key, receipt := range receipts {
		model := canonicalEmbeddingModel(receipt.Profile.Model)
		best := winners[model]
		consider(&best, receipt.Profile, model, key, receipt.SavedAt)
		if best.found {
			winners[model] = best
		}
	}
	return winners
}

// receiptClash is a receipt carried from the encode that replaced the receipt
// pinning oldModel in the trimmed snapshot.
type receiptClash struct{ key, oldModel, newModel string }

// pinClash reports a carried receipt that replaced a model's pin in the
// trimmed snapshot while no carried receipt of that model supersedes the pin.
// Without one, every model selects the same receipt in the untrimmed engine as
// in the trimmed one with the carried frames applied (what the swap publishes
// and a reopen replays): a pin nothing replaced is in both and outranks every
// receipt the trim dropped for its model, and a replaced pin superseded by a
// carried receipt is superseded by it in both. It runs under the swap's lock
// and reads only the carried receipts.
func (t checkpointTrim) pinClash(carried []journalFrame) (receiptClash, bool) {
	if t.dropped == 0 {
		return receiptClash{}, false
	}
	last := map[string]semanticEmbeddingReceipt{}
	for _, frame := range carried {
		if isStateFrame(frame.Action) && frame.Delta != nil {
			maps.Copy(last, frame.Delta.Receipts)
		}
	}
	newest := receiptWinners(last)
	for key, receipt := range last {
		if pin, ok := t.pins[key]; ok && !pin.better(newest[pin.cohort.Model]) {
			return receiptClash{key: key, oldModel: pin.cohort.Model, newModel: canonicalEmbeddingModel(receipt.Profile.Model)}, true
		}
	}
	return receiptClash{}, false
}

// publishAfter is the engine to publish once the swap has landed: the trimmed
// engine with every carried frame applied. current is the engine published at
// the swap; only its receipts are replaced. With nothing dropped it is current,
// as before receipts were trimmed.
func (t checkpointTrim) publishAfter(current *snapshotData, carried []journalFrame) *snapshotData {
	if t.dropped == 0 {
		return current
	}
	receipts := maps.Clone(t.snap.EmbeddingReceipts)
	for _, frame := range carried {
		if isStateFrame(frame.Action) && frame.Delta != nil {
			for key, receipt := range frame.Delta.Receipts {
				receipts[key] = receipt
			}
		}
	}
	next := *current
	next.EmbeddingReceipts = receipts
	return &next
}

// checkpointTrimmed is the one INFO of a committed checkpoint that dropped
// receipts: kept and dropped are the snapshot's, with_carried_frames counts the
// engine after the frames carried from the encode.
func (s *Store) checkpointTrimmed(database, trigger string, sequence uint64, t checkpointTrim, after *snapshotData) {
	if t.dropped == 0 || s.log == nil {
		return
	}
	s.log.Info("palace checkpoint trimmed embedding receipts", "module", "palace", "operation", "checkpoint",
		"database", database, "trigger", trigger, "sequence", sequence, "receipts_kept", t.kept, "receipts_dropped", t.dropped,
		"receipts_with_carried_frames", len(after.EmbeddingReceipts), "debug_tail", receiptDebugTail, "trim_ms", t.took.Milliseconds())
}

// checkpointPinAbandoned is the one INFO of a checkpoint pinClash abandoned:
// the old snapshot, journal and published engine stay exactly as they were.
// Its temp file is removed before this, or, when another process holds it,
// left with checkpointTempLeft's WARN and removed at the next Open.
func (s *Store) checkpointPinAbandoned(database, trigger string, sequence uint64, clash receiptClash, carried int, encoded, held time.Duration) {
	if s.log == nil {
		return
	}
	s.log.Info("palace checkpoint abandoned", "module", "palace", "operation", "checkpoint", "database", database,
		"trigger", trigger, "sequence", sequence, "cause", "carried_receipt_replaced_pinned_receipt", "receipt_key", clash.key,
		"old_model", clash.oldModel, "new_model", clash.newModel, "carried_frames", carried,
		"encode_ms", encoded.Milliseconds(), "lock_hold_ms", held.Milliseconds(), "effect", "checkpoint skipped; next checkpoint trims")
}
