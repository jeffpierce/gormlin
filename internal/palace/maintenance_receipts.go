package palace

// maintenance_receipts.go — the MaintenanceReceipts family the Store owns.
//
// W-native file, written by the Store owner because ruling 42 puts this map in
// the Store. palace-projection-seam.v1.md places it in the snapshot,
// "preserved by every clone and compatibility path like the memory, embedding,
// index and graph receipt maps beside it", and
// contracts/catalog/command-receipt-retention.v1.md is the retention rule
// maintenance_receipt_retention.go implements for that one family. The repair
// command writes a receipt in its own clone-flush transaction
// (maintenance_repair_gates.go); nothing reads a receipt back to replay it.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maintenanceReceiptBound and maintenanceReceiptFloor are
	// command-receipt-retention.v1.md's numbers: at most 256 receipts per
	// family per database, and no receipt inside 24 hours is ever evicted.
	// The floor wins: a family may sit above its bound, and that overflow is
	// reported, never resolved by evicting a young receipt.
	maintenanceReceiptBound = 256
	maintenanceReceiptFloor = 24 * time.Hour
)

// maintenanceReceipt is one durable maintenance command receipt. Exported
// fields on an unexported type is the shape the other receipt families use:
// encoding/gob ignores unexported fields even in a private type. Retention
// reads CommandID, Family and SavedAt only, and no field carries a memory
// subject, content, keyword or vector.
type maintenanceReceipt struct {
	CommandID, RequestDigest, Database, Family string
	Action, Outcome, Cause, SavedAt            string
	// Writer is recorded provenance (who ran the command) and the receipt's
	// key encoding. Nothing refuses or branches on it.
	Writer *seam.WriterStamp
}

// maintenanceReceiptKey is the key a stored receipt lives under.
func maintenanceReceiptKey(r maintenanceReceipt) string { return receiptKeyFor(r.Writer, r.CommandID) }
