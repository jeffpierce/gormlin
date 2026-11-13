package dag

import (
	"context"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// maxLogExportRecords bounds the export receipts kept in one run's job body,
// which is rewritten whole on every change. The oldest receipt goes first.
const maxLogExportRecords = 50

// keepLogExport records a published transition log in the run's own job
// body, so the run's artifact list and its Jobs panel can show it after the
// export call has returned and after a restart.
func (s *Store) keepLogExport(receipt seam.DAGLogExportReceipt) error {
	dropped, kept := 0, 0
	err := s.mutate(receipt.RunID, func(r *runDoc) error {
		r.LogExports = append(r.LogExports, receipt)
		if n := len(r.LogExports); n > maxLogExportRecords {
			dropped = n - maxLogExportRecords
			r.LogExports = append([]seam.DAGLogExportReceipt(nil), r.LogExports[dropped:]...)
		}
		kept = len(r.LogExports)
		return nil
	})
	if err != nil {
		return err
	}
	s.log.Debug("dag.run.log_export_kept", "module", "dag", "run_id", receipt.RunID, "receipt_id", receipt.ReceiptID,
		"run_revision", receipt.RunRevision, "digest", receipt.Digest, "kept", kept, "dropped_oldest", dropped)
	return nil
}

// RunLogExports returns the transition-log export receipts kept with the run,
// oldest first.
func (s *Store) RunLogExports(_ context.Context, runID seam.OpaqueID) ([]seam.DAGLogExportReceipt, error) {
	var out []seam.DAGLogExportReceipt
	err := s.read(runID, func(r *runDoc) error {
		out = append(out, r.LogExports...)
		return nil
	})
	return out, err
}

// latestLogExport is the newest kept export receipt, or nil when the run has
// never had its transition log published.
func latestLogExport(r *runDoc) *seam.DAGLogExportReceipt {
	if len(r.LogExports) == 0 {
		return nil
	}
	latest := r.LogExports[len(r.LogExports)-1]
	return &latest
}
