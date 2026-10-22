package palace

// maintenance_receipts.go — the MaintenanceReceipts family the Store owns.
//
// W-native file, written by the Store owner because ruling 42 puts this map in
// the Store: the maintenance and audit leaves record through it and never keep
// their own copy. palace-projection-seam.v1.md places it in the snapshot,
// "preserved by every clone and compatibility path like the memory, embedding,
// index and graph receipt maps beside it", and
// contracts/catalog/command-receipt-retention.v1.md is the retention rule this
// file implements for that one family. Receipt identity, the replay-before-CAS
// order and the payload-conflict rejection belong to whichever command
// authority writes a receipt; this file owns where it lives and how long.
//
// A write is one transaction, the shape every Palace mutation uses: clone the
// snapshot, insert, bound the family inside that same clone, swap the pointer,
// persist, and put the previous snapshot back if the persist fails. So eviction
// is never a separate sweep, never happens on a read path, and a failed flush
// never leaves an accepted receipt in memory that no reopen would find.

import (
	"errors"
	"fmt"
	"sort"
	"time"
	"unicode/utf8"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// maintenanceReceiptBound and maintenanceReceiptFloor are
	// command-receipt-retention.v1.md's numbers: at most 256 receipts per
	// family per database, and no receipt inside 24 hours is ever evicted,
	// because the floor is what keeps a lost-reply retry inside the replay
	// window. The floor wins: a family may sit above its bound, and that
	// overflow is reported, never resolved by evicting a young receipt.
	maintenanceReceiptBound = 256
	maintenanceReceiptFloor = 24 * time.Hour
	maxMaintenanceFamily    = 64
	maxMaintenanceField     = 256
)

// maintenanceReceipt is one durable maintenance command receipt. Exported
// fields on an unexported type is the shape the other receipt families use:
// encoding/gob ignores unexported fields even in a private type. Retention
// reads CommandID, Family and SavedAt only, and no field carries a memory
// subject, content, keyword or vector.
type maintenanceReceipt struct {
	CommandID, RequestDigest, Database, Family string
	Action, Outcome, Cause, SavedAt            string
	// Writer is the receipt's key principal and replayed provenance. nil marks
	// a receipt stored before writer tracking (bare command_id key).
	Writer *seam.WriterStamp
}

func maintenanceReceiptWriter(r maintenanceReceipt) *seam.WriterStamp { return r.Writer }

// maintenanceReceiptKey is the key a stored receipt lives under: composite for
// a writer-tracked receipt, the bare command id for a legacy one.
func maintenanceReceiptKey(r maintenanceReceipt) string { return receiptKeyFor(r.Writer, r.CommandID) }

// maintenanceFamilyCensus is what an operator surface states: the population
// and the bound as facts, plus whether the family is currently over its bound.
// A surface never claims a population is bounded while it is over the bound.
type maintenanceFamilyCensus struct {
	Database, Family, OldestSavedAt string
	Population, Bound, InsideFloor  int
	Overflow                        bool
}

// lookupMaintenanceReceipt answers a replay from the published snapshot for
// the caller's own (principal, command_id) pair. The found/not-found
// distinction is the caller's to log: a retry from outside the replay window
// must be tellable from a first attempt. receiptLegacy means a pre-tracking
// receipt holds the same bare command id; the caller refuses, never replays.
func (s *Store) lookupMaintenanceReceipt(database, commandID string, writer seam.WriterStamp) (maintenanceReceipt, receiptLookup) {
	if s == nil {
		return maintenanceReceipt{}, receiptMiss
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return maintenanceReceipt{}, receiptMiss
	}
	return lookupReceipt(engine.MaintenanceReceipts, writer, commandID, maintenanceReceiptWriter)
}

// recordMaintenanceReceipt stores one receipt, bounds its family, and persists
// the snapshot in one flush. It replays an identical prior receipt instead of
// writing twice, and refuses a command id that arrives with a different
// payload. The bool reports a replay. in.Writer is the receipt's writer; a
// receipt recorded without one is stamped host-api and logged, never legacy.
func (s *Store) recordMaintenanceReceipt(in maintenanceReceipt) (maintenanceReceipt, bool, error) {
	if s == nil {
		return maintenanceReceipt{}, false, maintenanceError(seam.CodeRouteUnavailable, seam.PhaseRouting,
			seam.RetryExplicitPolicyOnly, "The Palace maintenance receipt store is unavailable.", "store_unavailable")
	}
	if err := validMaintenanceReceipt(in); err != nil {
		return maintenanceReceipt{}, false, maintenanceError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
			seam.RetryNever, "The Palace maintenance receipt is invalid.", err.Error())
	}
	now := time.Now().UTC()
	if in.SavedAt == "" {
		in.SavedAt = now.Format(time.RFC3339Nano)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(in.Database)
	if err != nil {
		s.maintenanceDiagnostic("warn", in, 0, 0, 0, "unavailable", "snapshot_unavailable", "")
		return maintenanceReceipt{}, false, maintenanceError(seam.CodeRouteUnavailable, seam.PhaseRouting,
			seam.RetryExplicitPolicyOnly, "The named Palace database is unavailable.", "snapshot_unavailable")
	}
	if in.Writer == nil {
		in.Writer = stampPtr(s.writerStamp(nil, "recordMaintenanceReceipt"))
	}
	stored, found := lookupReceipt(engine.MaintenanceReceipts, *in.Writer, in.CommandID, maintenanceReceiptWriter)
	if found == receiptLegacy {
		s.maintenanceDiagnostic("warn", in, 0, 0, 0, "refused", "legacy_receipt_without_writer", "")
		return maintenanceReceipt{}, false, s.legacyReceiptRefusal("maintenance", in.Database, in.CommandID, *in.Writer)
	}
	if found == receiptHit {
		population, oldest := maintenanceFamilyState(engine.MaintenanceReceipts, stored.Family, now)
		if stored.RequestDigest != in.RequestDigest || stored.Family != in.Family || stored.Action != in.Action {
			s.maintenanceDiagnostic("warn", in, population, population, 0, "conflict", "command_payload_conflict", oldest)
			return maintenanceReceipt{}, false, maintenanceError(seam.CodeCommitConflict, seam.PhaseReconciliation,
				seam.RetryReconcileFirst, "The maintenance command conflicts with an existing receipt.", "command_payload_conflict")
		}
		s.maintenanceDiagnostic("info", in, population, population, 0, "replay", "receipt_replayed", oldest, "replayed_saved_at", stored.SavedAt)
		return stored, true, nil
	}
	candidate := cloneSnapshot(engine)
	candidate.MaintenanceReceipts[maintenanceReceiptKey(in)] = in
	outcome := evictMaintenanceFamily(candidate.MaintenanceReceipts, in.Family, maintenanceReceiptKey(in), now)
	s.engines[in.Database] = candidate
	if err := s.saveSnapshotLocked(in.Database); err != nil {
		s.engines[in.Database] = engine
		population, oldest := maintenanceFamilyState(engine.MaintenanceReceipts, in.Family, now)
		s.maintenanceDiagnostic("warn", in, population, population, 0, "failed", "snapshot_save_failed", oldest)
		return maintenanceReceipt{}, false, maintenanceError(seam.CodeCommitConflict, seam.PhaseCommit,
			seam.RetryReconcileFirst, "The maintenance receipt could not be persisted.", "snapshot_save_failed")
	}
	cause, level := "receipt_recorded", "info"
	if outcome.overflow {
		cause, level = "receipt_family_overflow", "warn"
	}
	s.maintenanceDiagnostic(level, in, outcome.populationBefore, outcome.populationAfter, outcome.evicted,
		"applied", cause, outcome.oldestRetained, "inside_floor", outcome.insideFloor, "bound", maintenanceReceiptBound)
	return in, false, nil
}

// maintenanceReceiptCensus reports every family in one database, in a stable
// order, for the operator surface and for backup's coverage of this map.
func (s *Store) maintenanceReceiptCensus(database string) []maintenanceFamilyCensus {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	engine, err := s.readExistingEngineLocked(database)
	if err != nil {
		return nil
	}
	rows := engine.MaintenanceReceipts
	families := map[string]struct{}{}
	for _, receipt := range rows {
		families[receipt.Family] = struct{}{}
	}
	now := time.Now().UTC()
	out := make([]maintenanceFamilyCensus, 0, len(families))
	for family := range families {
		population, insideFloor, oldest := maintenanceFamilyFacts(rows, family, now)
		out = append(out, maintenanceFamilyCensus{Database: database, Family: family, OldestSavedAt: oldest,
			Population: population, Bound: maintenanceReceiptBound, InsideFloor: insideFloor,
			Overflow: population > maintenanceReceiptBound})
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Family < out[j].Family })
	return out
}

// maintenanceFamilyState reports the population and oldest retained instant, so
// a replay, a conflict and a failed flush all state the same two facts an
// eviction states instead of an invented zero.
func maintenanceFamilyState(rows map[string]maintenanceReceipt, family string, now time.Time) (int, string) {
	population, _, oldest := maintenanceFamilyFacts(rows, family, now)
	return population, oldest
}

func validMaintenanceReceipt(in maintenanceReceipt) error {
	if in.CommandID == "" || len([]byte(in.CommandID)) > maxMemoryCommandID || !utf8.ValidString(in.CommandID) {
		return errors.New("maintenance command id is invalid")
	}
	if in.Database == "" || !validName(in.Database) || len([]byte(in.Database)) > maxInstructionDatabase || !utf8.ValidString(in.Database) {
		return errors.New("maintenance database is invalid")
	}
	if in.Family == "" || len([]byte(in.Family)) > maxMaintenanceFamily || !utf8.ValidString(in.Family) {
		return errors.New("maintenance receipt family is invalid")
	}
	for _, field := range []string{in.RequestDigest, in.Action, in.Outcome, in.Cause, in.SavedAt} {
		if len([]byte(field)) > maxMaintenanceField || !utf8.ValidString(field) {
			return errors.New("maintenance receipt field is invalid")
		}
	}
	if in.SavedAt != "" {
		if _, err := time.Parse(time.RFC3339Nano, in.SavedAt); err != nil {
			return fmt.Errorf("maintenance receipt saved-at is unreadable: %w", err)
		}
	}
	return nil
}

func maintenanceError(code seam.Code, phase seam.Phase, retry seam.Retryability, message, cause string) error {
	return seam.TypedError{Code: code, Phase: phase, Retryability: retry, Fallback: seam.FallbackNever,
		Resumption: seam.ResumptionNone, Presentation: seam.PresentationUserAction, Message: message,
		UnderlyingCause: seam.UnderlyingCause{Source: "internal/palace", Type: cause, Message: cause}}
}

// maintenanceDiagnostic records what the retention contract requires: the
// family, the database, the population before and after, the number evicted,
// the oldest retained instant, and whether this was a replay, an overflow or an
// ordinary write. Command ids are receipt identity and are recorded; nothing
// from a memory record is.
func (s *Store) maintenanceDiagnostic(level string, in maintenanceReceipt, before, after, evicted int, outcome, cause, oldestRetained string, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", "palace", "operation", "maintenance_receipt", "command_id", in.CommandID,
		"database", in.Database, "family", in.Family, "action", in.Action,
		"population_before", before, "population_after", after, "evicted", evicted,
		"oldest_retained", oldestRetained, "outcome", outcome, "cause", cause}
	args = append(args, extra...)
	if level == "warn" {
		s.log.Warn("palace maintenance receipt", args...)
		return
	}
	s.log.Info("palace maintenance receipt", args...)
}
