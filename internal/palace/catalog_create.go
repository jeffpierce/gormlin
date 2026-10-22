package palace

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// One receipt per successfully created database is enough: names cannot be
// created twice and there is no delete operation. These bytes live beside the
// catalog and crosslink state in _gormlin-meta.gob, not in the ledger.
type databaseCreateReceipt struct {
	CommandID, RequestDigest, Name, Description, CreatedAt, SavedAt string
	// Writer is the receipt's key principal and replayed provenance. nil marks
	// a receipt stored before writer tracking (bare command_id key).
	Writer *seam.WriterStamp
}

func databaseCreateReceiptWriter(r databaseCreateReceipt) *seam.WriterStamp { return r.Writer }

func validCreateDatabase(in seam.PalaceDatabaseCreate) bool {
	if len(in.CommandID) == 0 || len(in.CommandID) > 128 || !utf8.ValidString(in.CommandID) ||
		len(in.Name) == 0 || len(in.Name) > 64 || !validName(in.Name) ||
		!utf8.ValidString(in.Description) || len(in.Description) > 256 ||
		containsControl(in.CommandID) || containsControl(in.Description) {
		return false
	}
	for index := 0; index < len(in.Name); index++ {
		c := in.Name[index]
		if c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9' || index > 0 && (c == '_' || c == '-') {
			continue
		}
		return false
	}
	return true
}

func containsControl(value string) bool {
	for _, r := range value {
		if unicode.IsControl(r) {
			return true
		}
	}
	return false
}

func databaseCreateDigest(in seam.PalaceDatabaseCreate) string {
	raw, _ := json.Marshal(in)
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func databaseCreateError(code seam.Code, phase seam.Phase, cause seam.RefusalCause, message, detail string) error {
	retry := seam.RetryReconcileFirst
	if code == seam.CodeProtocolUnqualified || code == seam.CodeCommitConflict {
		retry = seam.RetryNever
	}
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry,
		Fallback: seam.FallbackNever, Resumption: seam.ResumptionNone,
		Presentation: seam.PresentationUserAction, Message: message, CauseType: cause,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: detail, Message: detail}}
}

func (s *Store) databaseCreateLog(commandID, name, outcome, cause string) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "database_create", "command_id", commandID,
		"database", name, "outcome", outcome, "cause", cause}
	if outcome == "applied" || outcome == "replayed" {
		s.log.Info("palace database creation", args...)
	} else {
		s.log.Warn("palace database creation", args...)
	}
}

func databaseCreateWire(r databaseCreateReceipt, replayed bool) seam.PalaceDatabaseCreateReceipt {
	return seam.PalaceDatabaseCreateReceipt{CommandID: r.CommandID,
		Database: seam.PalaceDatabase{Name: r.Name, Description: r.Description, CreatedAt: r.CreatedAt},
		SavedAt:  r.SavedAt, Replayed: replayed}
}

// CreateDatabase is the explicit catalog writer. A new snapshot is persisted
// before its catalog entry; a crash between them leaves an empty orphan that
// the same command may inspect and adopt, never a catalogued missing snapshot.
func (s *Store) CreateDatabase(ctx context.Context, in seam.PalaceDatabaseCreate) (seam.PalaceDatabaseCreateReceipt, error) {
	if s == nil {
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseRouting,
			seam.RefusalCapabilityNotWired, "Palace database creation is unavailable.", "store_unavailable")
	}
	if !validCreateDatabase(in) {
		s.databaseCreateLog(in.CommandID, in.Name, "rejected", "invalid_request")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
			seam.RefusalMalformedRequest, "Use a database name of 1–64 letters, digits, _ or -, starting with a letter or digit; description is at most 256 UTF-8 bytes.", "invalid_request")
	}
	if ctx != nil && ctx.Err() != nil {
		return seam.PalaceDatabaseCreateReceipt{}, ctx.Err()
	}
	digest := databaseCreateDigest(in)
	writer := s.writerStamp(ctx, "CreateDatabase")
	s.mu.Lock()
	defer s.mu.Unlock()
	prior, found := lookupReceipt(s.databaseCreateReceipts, writer, in.CommandID, databaseCreateReceiptWriter)
	if found == receiptLegacy {
		s.databaseCreateLog(in.CommandID, in.Name, "refused", "legacy_receipt_without_writer")
		return seam.PalaceDatabaseCreateReceipt{}, s.legacyReceiptRefusal("database_create", in.Name, in.CommandID, writer)
	}
	if found == receiptHit {
		if prior.RequestDigest != digest || prior.Name != in.Name || prior.Description != in.Description {
			s.databaseCreateLog(in.CommandID, in.Name, "conflict", "command_payload_conflict")
			return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeCommitConflict, seam.PhaseReconciliation,
				seam.RefusalRevisionConflict, "This database command ID already belongs to another request.", "command_payload_conflict")
		}
		if _, exists := s.catalog[in.Name]; !exists {
			s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "receipt_catalog_mismatch")
			return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseReconciliation,
				seam.RefusalDependencyUnavailable, "The saved database receipt has no catalog entry.", "receipt_catalog_mismatch")
		}
		if _, err := s.readExistingEngineLocked(in.Name); err != nil {
			s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "receipt_snapshot_unavailable")
			return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseReconciliation,
				seam.RefusalDependencyUnavailable, "The saved database snapshot is unavailable.", "receipt_snapshot_unavailable")
		}
		s.databaseCreateLog(in.CommandID, in.Name, "replayed", "receipt_found")
		s.writerDecision("database_create_replay", in.Name, in.CommandID, writer, prior.Writer)
		return databaseCreateWire(prior, true), nil
	}
	if _, exists := s.catalog[in.Name]; exists {
		s.databaseCreateLog(in.CommandID, in.Name, "conflict", "database_exists")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeCommitConflict, seam.PhaseValidation,
			seam.RefusalRevisionConflict, "A Palace database with this name already exists.", "database_exists")
	}
	if ctx != nil && ctx.Err() != nil {
		return seam.PalaceDatabaseCreateReceipt{}, ctx.Err()
	}
	path := filepath.Join(s.dir, in.Name+".gob")
	previousEngine, hadEngine := s.engines[in.Name]
	createdSnapshot, err := s.prepareDatabaseSnapshotLocked(in.Name, path)
	if err != nil {
		if hadEngine {
			s.engines[in.Name] = previousEngine
		} else {
			delete(s.engines, in.Name)
		}
		s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "snapshot_prepare_failed")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseCommit,
			seam.RefusalDependencyUnavailable, "The Palace database snapshot could not be prepared.", "snapshot_prepare_failed")
	}
	now := time.Now().UTC().Format(time.RFC3339Nano)
	receipt := databaseCreateReceipt{CommandID: in.CommandID, RequestDigest: digest,
		Name: in.Name, Description: in.Description, CreatedAt: now, SavedAt: now, Writer: stampPtr(writer)}
	priorCatalog, priorReceipts := s.catalog, s.databaseCreateReceipts
	s.catalog = make(map[string]*DatabaseMeta, len(priorCatalog)+1)
	for name, meta := range priorCatalog {
		s.catalog[name] = meta
	}
	s.catalog[in.Name] = &DatabaseMeta{Name: in.Name, Description: in.Description, CreatedAt: time.Now().UTC()}
	receipt.CreatedAt = s.catalog[in.Name].CreatedAt.Format(time.RFC3339Nano)
	s.databaseCreateReceipts = make(map[string]databaseCreateReceipt, len(priorReceipts)+1)
	for id, old := range priorReceipts {
		s.databaseCreateReceipts[id] = old
	}
	s.databaseCreateReceipts[receiptKeyFor(receipt.Writer, in.CommandID)] = receipt
	if err := s.saveCatalogLocked(); err != nil {
		s.catalog, s.databaseCreateReceipts = priorCatalog, priorReceipts
		if hadEngine {
			s.engines[in.Name] = previousEngine
		} else {
			delete(s.engines, in.Name)
		}
		if createdSnapshot {
			if removeErr := os.Remove(path); removeErr != nil && !errors.Is(removeErr, os.ErrNotExist) {
				s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "catalog_save_failed_orphan_retained")
			}
		}
		s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "catalog_save_failed")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseCommit,
			seam.RefusalDependencyUnavailable, "The Palace catalog could not be saved; retry this command.", "catalog_save_failed")
	}
	s.databaseCreateLog(in.CommandID, in.Name, "applied", "catalog_persisted")
	s.writerDecision("database_create", in.Name, in.CommandID, writer, nil)
	return databaseCreateWire(receipt, false), nil
}

// An existing uncatalogued snapshot may be the empty first half of a crashed
// create. A nonempty or unreadable orphan is never silently claimed or erased.
func (s *Store) prepareDatabaseSnapshotLocked(name, path string) (bool, error) {
	info, err := os.Lstat(path)
	if err == nil {
		if !info.Mode().IsRegular() {
			return false, errors.New("not a regular snapshot")
		}
		raw, readErr := os.ReadFile(path)
		if readErr != nil {
			return false, readErr
		}
		snap, decodeErr := decodeSnapshotBytes(raw)
		if decodeErr != nil || snap.Name != name || !emptyDatabaseSnapshot(snap) {
			return false, errors.New("uncatalogued snapshot requires operator repair")
		}
		s.engines[name] = snap
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	snap := &snapshotData{Name: name, NextID: 1}
	ensureSnapshotMaps(snap)
	s.engines[name] = snap
	if err := s.saveSnapshotLocked(name); err != nil {
		delete(s.engines, name)
		return false, err
	}
	return true, nil
}

func emptyDatabaseSnapshot(snap *snapshotData) bool {
	return snap.NextID <= 1 && snap.GraphRevision == 0 &&
		len(snap.Memories) == 0 && len(snap.OutEdges) == 0 && len(snap.InEdges) == 0 &&
		len(snap.BrowserImports) == 0 && len(snap.InstructionSnapshots) == 0 &&
		len(snap.MemoryReceipts) == 0 && len(snap.EmbeddingReceipts) == 0 &&
		len(snap.IndexRuns) == 0 && len(snap.IndexReceipts) == 0 &&
		len(snap.GraphReceipts) == 0 && len(snap.MaintenanceReceipts) == 0
}
