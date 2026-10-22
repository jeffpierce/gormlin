package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// semanticEmbeddingReceipt is private native idempotency state. The vector is
// deliberately absent: replay returns the saved operation facts, never data
// that could turn a receipt into a second embedding assertion.
type semanticEmbeddingReceipt struct {
	CommandID, RequestDigest, Database string
	MemoryID                           int64
	SourceUpdatedAt, InputSHA256       string
	InputBytes                         int
	Profile                            seam.PalaceEmbeddingProfile
	SavedAt                            string
	// Writer is the receipt's key principal and replayed provenance. nil marks
	// a receipt stored before writer tracking (bare command_id key). It is not
	// the memory's UpdatedBy: an embed never changes who wrote the memory.
	Writer *seam.WriterStamp
}

func embeddingReceiptWriter(r semanticEmbeddingReceipt) *seam.WriterStamp { return r.Writer }

// workerOwnedCommand reports whether the stamp is one of the host's own
// embedding workers. Their derived commands are deterministic and host-owned,
// so a pre-tracking receipt for the same command is the worker's own earlier
// work, not another caller's.
func workerOwnedCommand(w seam.WriterStamp) bool {
	return w.Kind == WriterKindIndexWorker || w.Kind == WriterKindAutoEmbedWorker
}

// embedReceipt finds the caller's embedding receipt. A legacy receipt with the
// same bare command_id is refused for a caller; for a host worker it is the
// worker's own pre-tracking work and replays (logged), so an index run
// interrupted before the upgrade can resume without re-embedding.
func (s *Store) embedReceipt(engine *snapshotData, writer seam.WriterStamp, in seam.PalaceEmbedRequest) (semanticEmbeddingReceipt, bool, error) {
	receipt, found := lookupReceipt(engine.EmbeddingReceipts, writer, in.CommandID, embeddingReceiptWriter)
	switch found {
	case receiptHit:
		return receipt, true, nil
	case receiptLegacy:
		if workerOwnedCommand(writer) {
			s.semanticDiagnostic("info", "palace semantic embed", "action", "embed", "command_id", in.CommandID, "database", in.Database,
				"memory_id", in.MemoryID, "writer_kind", writer.Kind, "decision", "worker_replays_legacy_receipt", "cause", "host_owned_deterministic_command")
			return receipt, true, nil
		}
		return semanticEmbeddingReceipt{}, false, s.legacyReceiptRefusal("embedding", in.Database, in.CommandID, writer)
	}
	return semanticEmbeddingReceipt{}, false, nil
}

func semanticReceiptWire(in semanticEmbeddingReceipt, replayed bool) seam.PalaceEmbedReceipt {
	return seam.PalaceEmbedReceipt{
		CommandID: in.CommandID, Database: in.Database, MemoryID: in.MemoryID,
		SourceUpdatedAt: in.SourceUpdatedAt, InputSHA256: in.InputSHA256,
		InputBytes: in.InputBytes, Profile: in.Profile, SavedAt: in.SavedAt,
		Replayed: replayed,
	}
}
