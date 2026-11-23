package dag

import (
	"context"
	"encoding/json"
	"fmt"

	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func (s *Store) recoverLogExportIndexTail(ctx context.Context, run seam.OpaqueID) (string, error) {
	var required bool
	if err := s.read(run, func(r *runDoc) error { required = r.LogExportIndex; return nil }); err != nil {
		return "", err
	}
	indexPath := fmt.Sprintf("jobs/%s.logexports or jobs/archive/%s.logexports", run, run)
	repaired := false
	err := s.withLogExportIndex(run, func(path string) error {
		indexPath = path
		recovered, err := recoverLogExportTail(path, run, required, func(receipt seam.DAGLogExportReceipt) error {
			if s.objects == nil {
				return fmt.Errorf("the object store is unavailable for receipt recovery")
			}
			ref := objects.Ref{Digest: receipt.Digest, MediaType: receipt.MediaType, Size: receipt.Size}
			canonical, pathErr := s.objects.Path(ref)
			if pathErr != nil || canonical != receipt.Path || s.objects.URI(ref) != receipt.URI {
				return fmt.Errorf("the retained receipt object identity cannot be verified")
			}
			raw, readErr := s.objects.Read(ctx, ref)
			if readErr != nil {
				return fmt.Errorf("verify retained receipt object: %w", readErr)
			}
			var document logExportDocument
			if json.Unmarshal(raw, &document) != nil || document.SchemaVersion != "gormlin.dag.log.document.v1" || document.RunID != receipt.RunID ||
				document.RunRevision != receipt.RunRevision || document.FirstSequence != receipt.FirstSequence || document.LastSequence != receipt.LastSequence ||
				document.PrunedThrough != receipt.PrunedThrough || document.EntryCount != receipt.EntryCount || len(document.Entries) != receipt.EntryCount {
				return fmt.Errorf("retained transition-log object does not match its receipt")
			}
			return nil
		})
		if err == nil && recovered != nil {
			repaired = true
			s.log.Info("dag.run.log_export_tail_recovered", "module", "dag", "run_id", run, "command_id", recovered.CommandID,
				"receipt_id", recovered.ReceiptID, "digest", recovered.Digest, "effect", "verified complete receipt newline restored")
		}
		return err
	})
	if repaired {
		if jobs, err := s.jobs(); err == nil {
			jobs.SidecarChanged(kindDAG)
		}
	}
	return indexPath, err
}

// findLogExportLocked finds an exact command in both legacy and indexed data.
func (s *Store) findLogExportLocked(r *runDoc, command seam.OpaqueID) (seam.DAGLogExportReceipt, bool, error) {
	var found seam.DAGLogExportReceipt
	cursor := ""
	for {
		rows, next, err := s.logExportPage(r, cursor, logExportPageSize, -1)
		if err != nil {
			return found, false, err
		}
		for _, row := range rows {
			if row.CommandID != command {
				continue
			}
			if found.ReceiptID != "" && found.ReceiptID != row.ReceiptID {
				return found, false, fmt.Errorf("log export command has conflicting retained receipts")
			}
			found = row
		}
		if next == "" {
			return found, found.ReceiptID != "", nil
		}
		if next == cursor {
			return found, false, fmt.Errorf("log export cursor did not advance")
		}
		cursor = next
	}
}

func (s *Store) findLogExport(ctx context.Context, run, command seam.OpaqueID) (seam.DAGLogExportReceipt, bool, error) {
	var out seam.DAGLogExportReceipt
	var found bool
	err := s.read(run, func(r *runDoc) error { var err error; out, found, err = s.findLogExportLocked(r, command); return err })
	return out, found, err
}

// keepLogExport marks the index before appending the first record, so a
// missing sidecar after a successful append is never mistaken for no exports.
// A retry after an uncertain append returns the exact retained receipt.
func (s *Store) keepLogExport(receipt seam.DAGLogExportReceipt) (seam.DAGLogExportReceipt, error) {
	var notices []func()
	rl := s.runLock(receipt.RunID) // a run write in flight finishes first; this path writes the run file under the registry lock
	rl.Lock()
	defer rl.Unlock()
	s.mu.Lock()
	defer func() {
		original := recover()
		s.mu.Unlock()
		defer func() {
			if original != nil {
				panic(original)
			}
		}()
		flushRunNotices(&notices)
	}()
	if err := s.loadLocked(&notices); err != nil {
		return seam.DAGLogExportReceipt{}, err
	}
	r := s.reg.runs[receipt.RunID]
	if r == nil {
		return seam.DAGLogExportReceipt{}, invalid("run_missing", "The DAG run does not exist.")
	}
	prior, found, err := s.findLogExportLocked(r, receipt.CommandID)
	if err != nil {
		return seam.DAGLogExportReceipt{}, err
	}
	if found {
		return prior, nil
	}
	if !r.LogExportIndex {
		if err = s.withLogExportIndex(receipt.RunID, ensureLogExportIndex); err != nil {
			return seam.DAGLogExportReceipt{}, err
		}
		updated, cloneErr := cloneRun(r)
		if cloneErr != nil {
			return seam.DAGLogExportReceipt{}, cloneErr
		}
		updated.LogExportIndex = true
		if err = s.persistDeferred(updated, &notices); err != nil {
			return seam.DAGLogExportReceipt{}, err
		}
		s.reg.runs[receipt.RunID] = updated
		r = updated
	}
	if err = s.withLogExportIndex(receipt.RunID, func(path string) error { return appendLogExport(path, receipt) }); err != nil {
		return seam.DAGLogExportReceipt{}, err
	}
	s.reg.catalog++
	if jobs, err := s.jobs(); err == nil {
		notices = append(notices, func() { jobs.SidecarChanged(kindDAG) })
	}
	notices = append(notices, func() {
		s.log.Info("dag.run.log_export_kept", "module", "dag", "run_id", receipt.RunID, "command_id", receipt.CommandID,
			"receipt_id", receipt.ReceiptID, "run_revision", receipt.RunRevision, "digest", receipt.Digest, "effect", "export indexed")
	})
	return receipt, nil
}
