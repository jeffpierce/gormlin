// W-native; no quarry provenance.
//
// index_receipts.go reads the index command receipts through the writer key
// (docs/contracts/palace-face-access.md section 2): a receipt belongs to the
// (principal, command_id) pair that wrote it. A legacy receipt holding the same
// bare command_id is refused, never assigned to the caller.
package palace

import (
	"github.com/jeffpierce/gormlin/internal/seam"
)

func indexReceiptWriter(r indexCommandReceipt) *seam.WriterStamp { return r.Writer }

// readStartReceipt answers a start command from its receipt when the caller's
// own (principal, command_id) pair already has one. replay is false on a miss.
func (s *IndexService) readStartReceipt(in seam.PalaceIndexStart, digest string, writer seam.WriterStamp) (bool, seam.PalaceIndexRun, error) {
	return s.readIndexReceipt(in.Database, in.CommandID, digest, "start", writer, "The index command conflicts with an existing receipt.")
}

// readControlReceipt is the same read for a stop/resume command.
func (s *IndexService) readControlReceipt(in seam.PalaceIndexControl, digest string, writer seam.WriterStamp) (bool, seam.PalaceIndexRun, error) {
	return s.readIndexReceipt(in.Database, in.CommandID, digest, in.Action, writer, "The index control command conflicts with an existing receipt.")
}

func (s *IndexService) readIndexReceipt(database, commandID, digest, action string, writer seam.WriterStamp, conflict string) (bool, seam.PalaceIndexRun, error) {
	s.store.mu.Lock()
	defer s.store.mu.Unlock()
	engine, err := s.store.readExistingEngineLocked(database)
	if err != nil {
		return false, seam.PalaceIndexRun{}, indexError(seam.CodeRouteUnavailable, seam.PhaseRouting, seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	receipt, found := lookupReceipt(engine.IndexReceipts, writer, commandID, indexReceiptWriter)
	switch found {
	case receiptMiss:
		return false, seam.PalaceIndexRun{}, nil
	case receiptLegacy:
		return false, seam.PalaceIndexRun{}, s.store.legacyReceiptRefusal("index", database, commandID, writer)
	}
	if receipt.RequestDigest != digest || receipt.Database != database || receipt.Action != action {
		return false, seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, conflict, "command_payload_conflict")
	}
	run, ok := engine.IndexRuns[receipt.RunID]
	if !ok {
		return false, seam.PalaceIndexRun{}, indexError(seam.CodeCommitConflict, seam.PhaseReconciliation, seam.RetryReconcileFirst, "The retained index run is unavailable.", "run_receipt_missing")
	}
	s.store.writerDecision("index_"+action+"_replay", database, commandID, writer, receipt.Writer)
	return true, indexRunWire(run), nil
}
