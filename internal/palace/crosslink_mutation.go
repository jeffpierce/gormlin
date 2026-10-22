package palace

// crosslink_mutation.go — gormlin.palace.crosslink.mutate.v1: the one writer of
// crosslink bytes (contracts/catalog/palace-port-manifest.v1.md row 299,
// owns_bytes yes). Split at a function boundary: the command is here, its
// request validation, digest and diagnostics are in
// crosslink_mutation_request.go under this same header.
//
// W-native; no quarry provenance. Reference only:
// internal/palace/dbmanager_cross.go and internal/palace/dbmanager_cross_class.go
// @ db473fe6225d9a91db429be4e9971df576db17d7 for the endpoint-existence check
// and for class-in-identity dedup. The quarry has no command id, no revision
// fence and no receipt on this surface, and its LinkCrossUniqueClass and
// UnlinkCrossClass are named in the manifest as not ported; the W command below
// is written to palace-crosslink.v1.md "Crosslink commands and receipts".
//
// divergences: R22 a stored strength above 1 is lifted to confidence 1 and the
// exact stored value is preserved in the receipt, never refused, because
// refusing it would make old data unreadable; the stored row keeps the number
// it was written with. R21/R43 the rows, the revision and the receipt are
// additive fields of `_gormlin-meta.gob` and are flushed in one write, so no
// crosslink write touches a per-database snapshot or changes any database
// Generation digest. R6 the revision lives in that file and never on a
// Generation.
//
// Not in this file, and not stubbed anywhere: the cross-database READ path and
// its SetProjection are crosslink_query.go, crosslink_follow.go and
// crosslink_follow_projection.go (manifest row 301), and legacy `_meta.gob`
// adoption is crosslink_legacy_import.go (row 300), which classifies on read
// through palace-authority-maintenance.v1.md's one shared legacy edge-class
// classifier in edge_class_classify.go (ruling 44, manifest row 197). Both have
// landed; this file remains the one WRITER.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MutateCrosslink applies one link or unlink between two catalogued databases.
//
// Order is the contract's, exactly: validate, then under the store lock check
// both databases are catalogued and loadable, then replay the command key
// before the revision fence, then the fence, then the endpoint and identity
// facts, then one atomic apply of rows, revision and receipt in a cloned state
// flushed to the catalog file.
func (s *Store) MutateCrosslink(ctx context.Context, in seam.PalaceCrosslinkMutation) (seam.PalaceCrosslinkReceipt, error) {
	started := time.Now()
	if s == nil {
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting,
			seam.RetryExplicitPolicyOnly, "The Palace crosslink service is unavailable.", "store_unavailable")
	}
	if err := contextErr(ctx); err != nil {
		return seam.PalaceCrosslinkReceipt{}, err
	}
	if err := validateCrosslinkMutation(in); err != nil {
		s.crosslinkDiagnostic(in, 0, 0, 0, 0, "refused", err.Error(), started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
			seam.RetryNever, "The Palace crosslink request is invalid.", err.Error())
	}
	digest := crosslinkMutationDigest(in)
	requested := *in.ExpectedRevision
	writer := s.writerStamp(ctx, "MutateCrosslink")

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := contextErr(ctx); err != nil {
		return seam.PalaceCrosslinkReceipt{}, err
	}
	source, target, err := s.crosslinkEndpointEnginesLocked(in)
	if err != nil {
		s.crosslinkDiagnostic(in, requested, 0, 0, 0, "unavailable", err.Error(), started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting,
			seam.RetryExplicitPolicyOnly, "A named Palace database is unavailable.", err.Error())
	}
	state := s.crosslinkStateLocked()

	receipt, found := lookupReceipt(state.receipts, writer, in.CommandID, crosslinkReceiptWriter)
	if found == receiptLegacy {
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "refused", "legacy_receipt_without_writer", started)
		return seam.PalaceCrosslinkReceipt{}, s.legacyReceiptRefusal("crosslink", in.SourceDB+"->"+in.TargetDB, in.CommandID, writer)
	}
	if found == receiptHit {
		sourceDB, targetDB := receipt.databasePair()
		if receipt.RequestDigest != digest || sourceDB != in.SourceDB || targetDB != in.TargetDB || receipt.Action != in.Action {
			s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "conflict", "command_payload_conflict", started)
			return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseReconciliation,
				seam.RetryReconcileFirst, "The crosslink command conflicts with an existing receipt.", "command_payload_conflict")
		}
		s.crosslinkDiagnostic(in, requested, receipt.CrosslinkRevision, receipt.Added, receipt.Removed, "replay", "receipt_replayed", started)
		s.writerDecision("crosslink_replay", in.SourceDB+"->"+in.TargetDB, in.CommandID, writer, receipt.Writer)
		return s.crosslinkReceiptWire(receipt, true), nil
	}
	if state.revision != requested {
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "stale", "crosslink_revision_mismatch", started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeGenerationStale, seam.PhaseValidation,
			seam.RetryReconcileFirst, "The crosslinks changed. Refresh them before editing.", "crosslink_revision_mismatch")
	}

	key := crosslinkIdentity{sourceDB: in.SourceDB, sourceID: in.SourceID, targetDB: in.TargetDB,
		targetID: in.TargetID, relationType: in.RelationType, class: EdgeClass(in.Class)}
	if in.Action == "link" {
		present, refusal := s.planCrosslinkLink(in, source, target, state, requested, started, key, writer)
		if refusal != nil {
			return seam.PalaceCrosslinkReceipt{}, refusal
		}
		if present != nil {
			return *present, nil
		}
	}
	if in.Action == "unlink" {
		// A crosslink to a deleted memory or database is dangling, and an
		// explicit unlink is its only repair, so this path deliberately does
		// not require either endpoint memory to exist.
		if _, ok := state.find(key); !ok {
			s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "rejected", "crosslink_row_missing", started)
			return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
				seam.RetryNever, "No matching crosslink was found.", "crosslink_row_missing")
		}
	}

	nextRevision, err := state.nextRevision()
	if err != nil {
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "failed", errorCause(err), started)
		return seam.PalaceCrosslinkReceipt{}, err
	}
	candidate := state.clone()
	now := time.Now().UTC()
	receipt = crosslinkMutationReceipt{CommandID: in.CommandID, RequestDigest: digest, Family: crosslinkReceiptFamily,
		Action: in.Action, SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB, TargetID: in.TargetID,
		RelationType: in.RelationType, Class: EdgeClass(in.Class), Bidirectional: in.Bidirectional,
		CrosslinkRevision: nextRevision, SavedAt: now.Format(time.RFC3339Nano), Writer: stampPtr(writer)}
	if in.Action == "link" {
		stored := *in.Strength
		_, clamped := liftConfidenceFromStrength(stored)
		candidate.appendRow(&CrossDBEdge{SourceDB: in.SourceDB, SourceID: in.SourceID,
			TargetDB: in.TargetDB, TargetID: in.TargetID, RelationType: in.RelationType,
			Class: EdgeClass(in.Class), Strength: stored, CreatedAt: now, CreatedBy: crosslinkCommandPath,
			Bidirectional: in.Bidirectional, AuthoredBy: stampPtr(writer)})
		receipt.Added, receipt.StoredStrength, receipt.StrengthClamped = 1, stored, clamped
	} else {
		receipt.Removed = candidate.remove(key)
	}
	candidate.revision = nextRevision
	candidate.receipts[crosslinkReceiptKey(receipt)] = receipt
	eviction := evictCrosslinkReceipts(candidate.receipts, crosslinkReceiptKey(receipt), now)
	if err := contextErr(ctx); err != nil {
		return seam.PalaceCrosslinkReceipt{}, err
	}
	if err := s.commitCrosslinkStateLocked(candidate); err != nil {
		s.crosslinkDiagnostic(in, requested, nextRevision, receipt.Added, receipt.Removed, "failed", "catalog_save_failed", started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit,
			seam.RetryReconcileFirst, "The crosslink change could not be persisted.", "catalog_save_failed")
	}
	s.crosslinkRetentionDiagnostic(in, eviction)
	s.crosslinkDiagnostic(in, requested, nextRevision, receipt.Added, receipt.Removed, "applied", "catalog_persisted", started)
	s.writerDecision("crosslink_"+in.Action, in.SourceDB+"->"+in.TargetDB, in.CommandID, writer, nil)
	return s.crosslinkReceiptWire(receipt, false), nil
}

// planCrosslinkLink is the link-only admission: both endpoint memories must
// exist, an exact duplicate applies nothing, and the capacity bound refuses
// rather than trimming. It returns (nil, nil) when the link may proceed, a
// non-nil receipt for the already-present outcome, or a refusal.
func (s *Store) planCrosslinkLink(in seam.PalaceCrosslinkMutation, source, target *snapshotData,
	state *crosslinkState, requested uint64, started time.Time, key crosslinkIdentity, writer seam.WriterStamp,
) (*seam.PalaceCrosslinkReceipt, error) {
	if !crosslinkMemoryExists(source, in.SourceID) || !crosslinkMemoryExists(target, in.TargetID) {
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "rejected", "memory_missing", started)
		return nil, graphError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryReconcileFirst,
			"A selected crosslink endpoint is unavailable.", "memory_missing")
	}
	if existing, ok := state.find(key); ok {
		// Already present: nothing applied, no revision advance, no bytes
		// written, and therefore no durable receipt — an outcome distinct from
		// a write and from a replay, reported with the existing row's handle
		// and creation time.
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "already_present", "crosslink_row_present", started)
		wire := s.crosslinkReceiptWire(crosslinkMutationReceipt{CommandID: in.CommandID, Family: crosslinkReceiptFamily, Writer: stampPtr(writer),
			Action: in.Action, SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB,
			TargetID: in.TargetID, RelationType: in.RelationType, Class: EdgeClass(in.Class),
			Bidirectional: in.Bidirectional, CrosslinkRevision: state.revision,
			SavedAt: time.Now().UTC().Format(time.RFC3339Nano), AlreadyPresent: true,
			ExistingID: existing.ID, ExistingCreatedAt: existing.CreatedAt.UTC().Format(time.RFC3339Nano)}, false)
		return &wire, nil
	}
	if state.count() >= crosslinkCapacityBound {
		s.crosslinkDiagnostic(in, requested, state.revision, 0, 0, "refused", "crosslink_bound_exceeded", started)
		return nil, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryReconcileFirst,
			"The crosslink capacity bound was reached.", "crosslink_bound_exceeded")
	}
	return nil, nil
}

// crosslinkEndpointEnginesLocked proves both databases are catalogued and their
// snapshots load. A database that cannot be read is never an empty answer:
// nothing may conclude "no crosslinks" or "memory absent" from a failed load.
func (s *Store) crosslinkEndpointEnginesLocked(in seam.PalaceCrosslinkMutation) (*snapshotData, *snapshotData, error) {
	source, err := s.readExistingEngineLocked(in.SourceDB)
	if err != nil {
		return nil, nil, err
	}
	target, err := s.readExistingEngineLocked(in.TargetDB)
	if err != nil {
		return nil, nil, err
	}
	return source, target, nil
}

// crosslinkMemoryExists reads one endpoint's presence without bumping access
// tracking and without reading any memory body.
func crosslinkMemoryExists(engine *snapshotData, id int64) bool {
	if engine == nil {
		return false
	}
	memory, ok := engine.Memories[id]
	return ok && memory != nil && memory.ID == id
}

var _ seam.PalaceCrosslinkMutationService = (*Store)(nil)
