package palace

// crosslink_mutation.go — gormlin.palace.crosslink.mutate.v1: the one writer of
// crosslink bytes (it owns those bytes). Split at a function boundary: the command is here, its
// request validation and diagnostics are in crosslink_mutation_request.go.
// The receipt digest is in crosslink_replay.go.
//
// Gormlin-native; nothing ported. Reference only: the earlier implementation's
// cross-edge code, for the endpoint-existence check
// and for class-in-identity dedup. It has no command id, no revision
// fence and no receipt on this surface, and its LinkCrossUniqueClass and
// UnlinkCrossClass are not ported; the command below
// is its own design.
//
// divergences: a stored strength above 1 is lifted to confidence 1 and the
// exact stored value is preserved in the receipt, never refused, because
// refusing it would make old data unreadable; the stored row keeps the number
// it was written with. The rows, the revision and the receipt are
// additive fields of `_gormlin-meta.gob` and are flushed in one write, so no
// crosslink write touches a per-database snapshot or changes any database
// Generation digest. The revision lives in that file and never on a
// Generation.
//
// Not in this file, and not stubbed anywhere: the cross-database READ path and
// its SetProjection are crosslink_query.go, crosslink_follow.go and
// crosslink_follow_projection.go, and legacy `_meta.gob`
// adoption is crosslink_legacy_import.go, which classifies on read
// through the one shared legacy edge-class
// classifier in edge_class_classify.go. Both have
// landed; this file remains the one WRITER.

import (
	"context"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// MutateCrosslink applies one link or unlink between two named databases.
//
// Order is the contract's, exactly: validate, then under the store lock check
// link endpoints are catalogued and loadable, then checks identity facts and
// applies rows and revision in a cloned state flushed to the catalog file.
// Unlink can repair a dangling row without loading the missing database.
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
		s.crosslinkDiagnostic(in, EdgeClassUnclassified, 0, 0, 0, "refused", err.Error(), started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
			seam.RetryNever, "The Palace crosslink request is invalid.", err.Error())
	}
	class, err := crosslinkMutationClass(in.RelationType)
	if err != nil {
		s.crosslinkDiagnostic(in, class, 0, 0, 0, "refused", errorCause(err), started)
		return seam.PalaceCrosslinkReceipt{}, err
	}
	digest := crosslinkReplayDigest(in, class)
	writer := s.writerStamp(ctx, "MutateCrosslink")

	s.mu.Lock()
	defer s.mu.Unlock()
	if err := contextErr(ctx); err != nil {
		return seam.PalaceCrosslinkReceipt{}, err
	}
	state := s.crosslinkStateLocked()
	prior, err := state.replayResult(in, digest)
	if err != nil {
		s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "refused", errorCause(err), started)
		return seam.PalaceCrosslinkReceipt{}, err
	}
	if prior != nil {
		s.crosslinkDiagnostic(in, class, prior.CrosslinkRevision, int64(prior.Added), int64(prior.Removed), "replay", "receipt_replayed", started)
		return *prior, nil
	}

	key := crosslinkIdentity{sourceDB: in.SourceDB, sourceID: in.SourceID, targetDB: in.TargetDB,
		targetID: in.TargetID, relationType: in.RelationType, class: class}
	if in.Action == "link" {
		source, target, err := s.crosslinkEndpointEnginesLocked(in)
		if err != nil {
			s.crosslinkDiagnostic(in, class, 0, 0, 0, "unavailable", err.Error(), started)
			return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseRouting,
				seam.RetryExplicitPolicyOnly, "A named Palace database is unavailable.", err.Error())
		}
		present, refusal := s.planCrosslinkLink(in, source, target, state, started, key, writer)
		if refusal != nil {
			return seam.PalaceCrosslinkReceipt{}, refusal
		}
		if present != nil {
			candidate, err := state.clone()
			if err != nil {
				s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "failed", "metadata_detach_unsupported", started)
				return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseCommit,
					seam.RetryNever, "The crosslink metadata cannot be detached safely.", "metadata_detach_unsupported")
			}
			candidate.rememberReplay(in, digest, *present)
			if err := contextErr(ctx); err != nil {
				return seam.PalaceCrosslinkReceipt{}, err
			}
			if err := s.commitCrosslinkReplayOnlyLocked(candidate); err != nil {
				s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "failed", "catalog_save_failed", started)
				return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit,
					seam.RetrySafeAfterBackoff, "The crosslink result could not be persisted.", "catalog_save_failed")
			}
			s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "already_present", "receipt_persisted", started)
			return *present, nil
		}
	}
	if in.Action == "unlink" {
		// A crosslink to a deleted memory or database is dangling, and an
		// explicit unlink is its only repair, so this path deliberately does
		// not require either endpoint memory to exist.
		if _, ok := state.find(key); !ok {
			s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "rejected", "crosslink_row_missing", started)
			return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeProtocolUnqualified, seam.PhaseValidation,
				seam.RetryNever, "No matching crosslink was found.", "crosslink_row_missing")
		}
	}

	nextRevision, err := state.nextRevision()
	if err != nil {
		s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "failed", errorCause(err), started)
		return seam.PalaceCrosslinkReceipt{}, err
	}
	candidate, err := state.clone()
	if err != nil {
		s.crosslinkDiagnostic(in, class, state.revision, 0, 0, "failed", "metadata_detach_unsupported", started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseCommit,
			seam.RetryNever, "The crosslink metadata cannot be detached safely.", "metadata_detach_unsupported")
	}
	now := time.Now().UTC()
	receipt := crosslinkMutationReceipt{CommandID: in.CommandID, Family: crosslinkReceiptFamily,
		Action: in.Action, SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB, TargetID: in.TargetID,
		RelationType: in.RelationType, Class: class, Bidirectional: in.Bidirectional,
		CrosslinkRevision: nextRevision, SavedAt: now.Format(time.RFC3339Nano), Writer: stampPtr(writer)}
	if in.Action == "link" {
		stored := *in.Strength
		_, clamped := liftConfidenceFromStrength(stored)
		candidate.appendRow(&CrossDBEdge{SourceDB: in.SourceDB, SourceID: in.SourceID,
			TargetDB: in.TargetDB, TargetID: in.TargetID, RelationType: in.RelationType,
			Class: class, Strength: stored, CreatedAt: now, CreatedBy: crosslinkCommandPath,
			Bidirectional: in.Bidirectional, AuthoredBy: stampPtr(writer)})
		receipt.Added, receipt.StoredStrength, receipt.StrengthClamped = 1, stored, clamped
	} else {
		receipt.Removed = candidate.remove(key)
	}
	candidate.revision = nextRevision
	result := s.crosslinkReceiptWire(receipt)
	candidate.rememberReplay(in, digest, result)
	if err := contextErr(ctx); err != nil {
		return seam.PalaceCrosslinkReceipt{}, err
	}
	if err := s.commitCrosslinkStateLocked(candidate); err != nil {
		s.crosslinkDiagnostic(in, class, nextRevision, receipt.Added, receipt.Removed, "failed", "catalog_save_failed", started)
		return seam.PalaceCrosslinkReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit,
			seam.RetrySafeAfterBackoff, "The crosslink change could not be persisted.", "catalog_save_failed")
	}
	s.crosslinkDiagnostic(in, class, nextRevision, receipt.Added, receipt.Removed, "applied", "catalog_persisted", started)
	s.writerDecision("crosslink_"+in.Action, in.SourceDB+"->"+in.TargetDB, in.CommandID, writer)
	return result, nil
}

// planCrosslinkLink is the link-only admission: both endpoint memories must
// exist, an exact duplicate applies nothing, and the capacity bound refuses
// rather than trimming. It returns (nil, nil) when the link may proceed, a
// non-nil receipt for the already-present outcome, or a refusal.
func (s *Store) planCrosslinkLink(in seam.PalaceCrosslinkMutation, source, target *snapshotData,
	state *crosslinkState, started time.Time, key crosslinkIdentity, writer seam.WriterStamp,
) (*seam.PalaceCrosslinkReceipt, error) {
	if !crosslinkMemoryExists(source, in.SourceID) || !crosslinkMemoryExists(target, in.TargetID) {
		s.crosslinkDiagnostic(in, key.class, state.revision, 0, 0, "rejected", "memory_missing", started)
		return nil, graphError(seam.CodeGenerationStale, seam.PhaseValidation, seam.RetryAfterUserAction,
			"A selected crosslink endpoint is unavailable.", "memory_missing")
	}
	if existing, ok := state.find(key); ok {
		// Already present changes no row or revision. The caller persists the
		// resulting receipt separately so a later retry cannot create a new row.
		wire := s.crosslinkReceiptWire(crosslinkMutationReceipt{CommandID: in.CommandID, Family: crosslinkReceiptFamily, Writer: stampPtr(writer),
			Action: in.Action, SourceDB: in.SourceDB, SourceID: in.SourceID, TargetDB: in.TargetDB,
			TargetID: in.TargetID, RelationType: in.RelationType, Class: key.class,
			Bidirectional: in.Bidirectional, CrosslinkRevision: state.revision,
			SavedAt: time.Now().UTC().Format(time.RFC3339Nano), AlreadyPresent: true,
			ExistingID: existing.ID, ExistingCreatedAt: existing.CreatedAt.UTC().Format(time.RFC3339Nano)})
		return &wire, nil
	}
	if state.count() >= crosslinkCapacityBound {
		s.crosslinkDiagnostic(in, key.class, state.revision, 0, 0, "refused", "crosslink_bound_exceeded", started)
		return nil, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetryAfterUserAction,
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
