package palace

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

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

func databaseCreateError(code seam.Code, phase seam.Phase, cause seam.RefusalCause, message, detail string) error {
	retry := seam.RetrySafeAfterBackoff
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
	// An existing database or a malformed request is the caller's answer, not
	// a host fault: a receipt. Only a failed catalog write warns.
	if outcome != "unavailable" {
		s.log.Info("palace database creation", append(args, "receipt", true)...)
	} else {
		s.log.Warn("palace database creation", args...)
	}
}

func databaseCreateWire(in seam.PalaceDatabaseCreate, createdAt, savedAt string) seam.PalaceDatabaseCreateReceipt {
	return seam.PalaceDatabaseCreateReceipt{CommandID: in.CommandID,
		Database: seam.PalaceDatabase{Name: in.Name, Description: in.Description, CreatedAt: createdAt},
		SavedAt:  savedAt}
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
	writer := s.writerStamp(ctx, "CreateDatabase")
	s.mu.Lock()
	defer s.mu.Unlock()
	if _, exists := s.catalog[in.Name]; exists {
		s.databaseCreateLog(in.CommandID, in.Name, "conflict", "database_exists")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeCommitConflict, seam.PhaseValidation,
			seam.RefusalRevisionConflict, "A Palace database with this name already exists.", "database_exists")
	}
	if ctx != nil && ctx.Err() != nil {
		return seam.PalaceDatabaseCreateReceipt{}, ctx.Err()
	}
	path := filepath.Join(s.dir, in.Name+".gob")
	_, err := s.prepareDatabaseSnapshotLocked(in.Name, path)
	if err != nil {
		delete(s.engines, in.Name)
		s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "snapshot_prepare_failed")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseCommit,
			seam.RefusalDependencyUnavailable, "The Palace database artifacts could not be prepared: "+err.Error(), "snapshot_prepare_failed")
	}
	priorCatalog := s.catalog
	s.catalog = make(map[string]*DatabaseMeta, len(priorCatalog)+1)
	for name, meta := range priorCatalog {
		s.catalog[name] = meta
	}
	s.catalog[in.Name] = &DatabaseMeta{Name: in.Name, Description: in.Description, CreatedAt: time.Now().UTC()}
	if err := s.saveCatalogLocked(); err != nil {
		s.catalog = priorCatalog
		delete(s.engines, in.Name)
		// Retain the snapshot and its journal together for retry/adoption.

		s.databaseCreateLog(in.CommandID, in.Name, "unavailable", "catalog_save_failed")
		return seam.PalaceDatabaseCreateReceipt{}, databaseCreateError(seam.CodeRouteUnavailable, seam.PhaseCommit,
			seam.RefusalDependencyUnavailable, "The Palace catalog could not be saved; retry this command.", "catalog_save_failed")
	}
	s.databaseCreateLog(in.CommandID, in.Name, "applied", "catalog_persisted")
	s.writerDecision("database_create", in.Name, in.CommandID, writer)
	created := s.catalog[in.Name].CreatedAt.UTC().Format(time.RFC3339Nano)
	return databaseCreateWire(in, created, created), nil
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
		if decodeErr != nil {
			return false, decodeErr
		}
		wal, walErr := os.ReadFile(journalPath(s.dir, name))
		if walErr != nil && !errors.Is(walErr, os.ErrNotExist) {
			return false, walErr
		}
		// Inspect the complete artifact set without truncating or replacing it.
		snap, _, decodeErr = replayJournalArtifacts(raw, wal, name)
		if decodeErr != nil || snap.Name != name || !emptyDatabaseSnapshot(snap) {
			return false, errors.New("uncatalogued snapshot requires operator repair")
		}
		s.engines[name] = snap
		return false, nil
	}
	if !errors.Is(err, os.ErrNotExist) {
		return false, err
	}
	if err := rejectOrphanJournal(s.dir, name); err != nil {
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
		len(snap.EmbeddingReceipts) == 0 &&
		len(snap.IndexRuns) == 0 && len(snap.IndexReceipts) == 0 && len(snap.IndexControlReplay) == 0 &&
		len(snap.GraphReceipts) == 0
}
