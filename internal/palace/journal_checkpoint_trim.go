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
	return checkpointTrim{snap: &trimmed, kept: kept, dropped: dropped, took: time.Since(started)}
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
