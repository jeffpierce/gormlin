package dag

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"
	"testing"

	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/objects"
	"github.com/jeffpierce/gormlin/internal/seam"
)

type exportStateSink struct {
	mu     sync.Mutex
	topics []seam.StateTopic
}

func (s *exportStateSink) Changed(topic seam.StateTopic, _ string, _ int64) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.topics = append(s.topics, topic)
}
func (s *exportStateSink) take() []seam.StateTopic {
	s.mu.Lock()
	defer s.mu.Unlock()
	rows := s.topics
	s.topics = nil
	return rows
}

// This exercises the actual publishing owner and its job-home lifecycle with
// enough exports to cross both the old 50-record bound and a small page.
func TestTransitionLogExportIndexRetainsAndRecovers(t *testing.T) {
	ctx := context.Background()
	root := t.TempDir()
	h, err := homestest.Open(t, root, nil)
	if err != nil {
		t.Fatal(err)
	}
	sink := &exportStateSink{}
	h.Jobs.SetStateChangeSink(sink)
	newStore := func() *Store {
		return &Store{homes: h, log: slog.Default(), objects: &objects.Store{Root: filepath.Join(root, "objects")}}
	}
	s := newStore()
	r := &runDoc{RunID: "export-run", Principal: "p", State: "completed", Title: "run", CreatedAt: now()}
	if err = s.insert(r); err != nil {
		t.Fatal(err)
	}
	var first, last seam.DAGLogExportReceipt
	for i := 0; i < 55; i++ {
		if i == 1 {
			sink.take()
		}
		command := seam.DAGLogExportCommand{RunID: r.RunID, CommandID: seam.OpaqueID(fmt.Sprintf("export-%03d", i))}
		receipt, exportErr := s.ExportDAGLog(ctx, command)
		if exportErr != nil {
			t.Fatalf("export %d: %v", i, exportErr)
		}
		if i == 0 {
			first = receipt
		}
		if i == 1 {
			notified := false
			for _, topic := range sink.take() {
				if topic == seam.StateTopicDAG {
					notified = true
				}
			}
			if !notified {
				t.Fatal("index append did not refresh the DAG observation")
			}
		}
		last = receipt
	}
	replay, err := s.ExportDAGLog(ctx, seam.DAGLogExportCommand{RunID: r.RunID, CommandID: first.CommandID})
	if err != nil || !reflect.DeepEqual(replay, first) {
		t.Fatalf("exact replay = %+v, %v", replay, err)
	}
	readAll := func(store *Store) []seam.DAGLogExportReceipt {
		t.Helper()
		var rows []seam.DAGLogExportReceipt
		cursor := ""
		for {
			page, next, pageErr := store.RunLogExportsPage(ctx, r.RunID, cursor, 7)
			if pageErr != nil {
				t.Fatal(pageErr)
			}
			rows = append(rows, page...)
			if next == "" {
				break
			}
			if next == cursor {
				t.Fatal("cursor did not advance")
			}
			cursor = next
		}
		return rows
	}
	check := func(rows []seam.DAGLogExportReceipt) {
		t.Helper()
		if len(rows) != 55 || !reflect.DeepEqual(rows[0], first) || !reflect.DeepEqual(rows[len(rows)-1], last) {
			t.Fatalf("retained exports = %d", len(rows))
		}
	}
	check(readAll(s))
	if err = h.Jobs.Archive(string(r.RunID)); err != nil {
		t.Fatal(err)
	}
	if err = s.JobDropped(string(r.RunID), false); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Unarchive(string(r.RunID)); err != nil {
		t.Fatal(err)
	}
	job, err := h.Jobs.Read(string(r.RunID))
	if err != nil {
		t.Fatal(err)
	}
	if err = s.JobRestored(job); err != nil {
		t.Fatal(err)
	}
	s = newStore()
	check(readAll(s))
	if err = s.read(r.RunID, func(run *runDoc) error {
		snapshot, readErr := s.snapshotRun(ctx, run)
		if readErr != nil {
			return readErr
		}
		if snapshot.LogExport == nil || !reflect.DeepEqual(*snapshot.LogExport, last) {
			return fmt.Errorf("run header did not retain the latest export")
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	indexPath := ""
	if err = h.Jobs.WithSidecarPath(string(r.RunID), jobfiles.DAGLogExportsExt, func(path string) error { indexPath = path; return nil }); err != nil {
		t.Fatal(err)
	}
	good, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(indexPath, append(append([]byte(nil), good...), '{'), 0o600); err != nil {
		t.Fatal(err)
	}
	partial, readErr := s.RunLogExports(ctx, r.RunID)
	if readErr == nil || len(partial) != 55 {
		t.Fatalf("damaged index returned %d verified rows and error %v", len(partial), readErr)
	}
	if err = s.read(r.RunID, func(run *runDoc) error {
		snapshot, readErr := s.snapshotRun(ctx, run)
		if readErr != nil || snapshot.LogExportIssue == "" || snapshot.LogExport != nil {
			return fmt.Errorf("damaged latest export was not qualified: %+v %v", snapshot, readErr)
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	_, exportErr := s.ExportDAGLog(ctx, seam.DAGLogExportCommand{RunID: r.RunID, CommandID: "damaged-retry"})
	if exportErr == nil || !strings.Contains(exportErr.Error(), indexPath) || !strings.Contains(exportErr.Error(), "backup") {
		t.Fatalf("recovery guidance = %v", exportErr)
	}
	untouched, err := os.ReadFile(indexPath)
	if err != nil || !reflect.DeepEqual(untouched, append(append([]byte(nil), good...), '{')) {
		t.Fatal("uncertain partial index was changed")
	}
	if err = os.WriteFile(indexPath, good, 0o600); err != nil {
		t.Fatal(err)
	}
	check(readAll(s))
	// A fully formed receipt missing only its final newline is verified against
	// the object store and replayed with exactly its original identity.
	pending := last
	pending.CommandID, pending.ReceiptID = "recover-complete", "recover-receipt"
	raw, err := json.Marshal(pending)
	if err != nil {
		t.Fatal(err)
	}
	if err = os.WriteFile(indexPath, append(append([]byte(nil), good...), raw...), 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.ExportDAGLog(ctx, seam.DAGLogExportCommand{RunID: r.RunID, CommandID: pending.CommandID})
	if err != nil || !reflect.DeepEqual(recovered, pending) {
		t.Fatalf("complete tail recovery = %+v %v", recovered, err)
	}
	if rows, readErr := s.RunLogExports(ctx, r.RunID); readErr != nil || len(rows) != 56 {
		t.Fatalf("recovered rows=%d error=%v", len(rows), readErr)
	}
	goodAfterRecovery, err := os.ReadFile(indexPath)
	if err != nil {
		t.Fatal(err)
	}
	mismatched := pending
	mismatched.CommandID, mismatched.ReceiptID = "mismatched-command", "mismatched-receipt"
	mismatched.RunRevision++
	badRecord, err := json.Marshal(mismatched)
	if err != nil {
		t.Fatal(err)
	}
	withMismatch := append(append([]byte(nil), goodAfterRecovery...), badRecord...)
	if err = os.WriteFile(indexPath, withMismatch, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err = s.ExportDAGLog(ctx, seam.DAGLogExportCommand{RunID: r.RunID, CommandID: mismatched.CommandID}); err == nil {
		t.Fatal("mismatched object receipt was recovered")
	}
	stillUncertain, err := os.ReadFile(indexPath)
	if err != nil || !reflect.DeepEqual(stillUncertain, withMismatch) {
		t.Fatal("mismatched record was changed")
	}
	if err = os.Remove(indexPath); err != nil {
		t.Fatal(err)
	}
	if _, err = s.RunLogExports(ctx, r.RunID); err == nil {
		t.Fatal("missing indexed sidecar appeared complete")
	}
}

func TestLegacyLogExportIndexReportsUnknownEarlierHistory(t *testing.T) {
	ctx := context.Background()
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	s := &Store{homes: h, log: slog.Default()}
	r := &runDoc{RunID: "legacy-run", State: "completed", CreatedAt: now()}
	for i := 0; i < 50; i++ {
		r.LogExports = append(r.LogExports, seam.DAGLogExportReceipt{RunID: r.RunID, CommandID: seam.OpaqueID(fmt.Sprintf("old-%d", i)), ReceiptID: seam.OpaqueID(fmt.Sprintf("receipt-%d", i)), Digest: "legacy-digest"})
	}
	if err = s.insert(r); err != nil {
		t.Fatal(err)
	}
	newReceipt := seam.DAGLogExportReceipt{RunID: r.RunID, CommandID: "new", ReceiptID: "new-receipt", Digest: "new-digest"}
	if _, err = s.keepLogExport(newReceipt); err != nil {
		t.Fatal(err)
	}
	rows, err := s.RunLogExports(ctx, r.RunID)
	if !errors.Is(err, ErrLegacyLogExportsUnverified) || len(rows) != 51 || rows[0].ReceiptID != "receipt-0" || rows[50].ReceiptID != "new-receipt" {
		t.Fatalf("legacy evidence rows=%d err=%v", len(rows), err)
	}
}
