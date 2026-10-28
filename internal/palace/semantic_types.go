package palace

import "github.com/jeffpierce/gormlin/internal/seam"

// semanticEmbeddingReceipt is private native idempotency state. The vector is
// deliberately absent: replay returns the saved operation facts, never data
// that could turn a receipt into a second embedding assertion.
type semanticEmbeddingReceipt struct {
	CommandID, Database string
	MemoryID            int64
	SourceUpdatedAt, InputSHA256       string
	InputBytes                         int
	Profile                            seam.PalaceEmbeddingProfile
	SavedAt                            string
	// Writer is recorded provenance (who wrote the entry) and the receipt's key
	// encoding. Nothing refuses or branches on it. It is not
	// the memory's UpdatedBy: an embed never changes who wrote the memory.
	Writer *seam.WriterStamp
}

func semanticReceiptWire(in semanticEmbeddingReceipt) seam.PalaceEmbedReceipt {
	return seam.PalaceEmbedReceipt{
		CommandID: in.CommandID, Database: in.Database, MemoryID: in.MemoryID,
		SourceUpdatedAt: in.SourceUpdatedAt, InputSHA256: in.InputSHA256,
		InputBytes: in.InputBytes, Profile: in.Profile, SavedAt: in.SavedAt,
	}
}
