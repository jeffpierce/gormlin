package palace

// citation_edges_repair.go - the citation edge backfill: palace_citations
// action repair. It runs the same per-source step a memory write runs
// (citation_edges_plan.go) over every memory in the named databases, so a
// second run finds nothing to do. Dry run is the default and writes nothing;
// applying needs dry_run false and confirm true. Behavior reference: the
// quarry's citation rebuild apply mode (gormlin-app citation_rebuild.go,
// palace_maintenance_citations.go).

import (
	"context"
	"fmt"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// CitationMaxScopeDatabases bounds a citation scope. It is wider than a
// ViewSet's 16 so one pass can name every catalogued database.
const CitationMaxScopeDatabases = 256

// RepairCitations is the backfill command. Same-database rows are written as
// one checkpoint per changed database; cross-database rows and the pending
// set are one crosslink catalog write at the end.
func (s *Store) RepairCitations(ctx context.Context, in seam.PalaceCitationsRepairRequest) (seam.PalaceCitationsRepairReceipt, error) {
	started := time.Now()
	if s == nil {
		return seam.PalaceCitationsRepairReceipt{}, projectionUnavailable("The Palace store is unavailable.", "store_unavailable")
	}
	if !in.DryRun && !in.Confirm {
		return seam.PalaceCitationsRepairReceipt{}, projectionRefused("Applying a citation repair needs dry_run false and confirm true; run it with dry_run first.", "citation_repair_unconfirmed")
	}
	names, err := citationValidateScope(in.Databases)
	if err != nil {
		return seam.PalaceCitationsRepairReceipt{}, err
	}
	apply := !in.DryRun
	writer := s.writerStamp(ctx, "RepairCitations")
	lockDB := ""
	if len(names) == 1 {
		lockDB = names[0]
	}
	hold := s.lockFor("citation_repair", lockDB)
	defer hold.unlock()
	for _, name := range names {
		if _, ok := s.catalog[name]; !ok {
			return seam.PalaceCitationsRepairReceipt{}, projectionRefused(fmt.Sprintf("Palace database %q is not catalogued.", name), "citation_scope_invalid")
		}
	}
	now := time.Now().UTC()
	vocabulary := s.citationVocabularyLocked()
	load := s.citationLoaderLocked("", nil)
	cross, err := s.crosslinkStateLocked().clone()
	if err != nil {
		return seam.PalaceCitationsRepairReceipt{}, graphError(seam.CodeRouteUnavailable, seam.PhaseCommit, seam.RetryNever, "The crosslink metadata cannot be detached safely.", "metadata_detach_unsupported")
	}
	receipt := seam.PalaceCitationsRepairReceipt{DryRun: !apply}
	crossChanged := 0
	pending := map[MemoryRef]string{}
	for _, name := range names {
		if err := ctx.Err(); err != nil {
			return seam.PalaceCitationsRepairReceipt{}, err
		}
		row, changedCross, err := s.repairCitationDatabaseLocked(name, load, vocabulary, cross, pending, apply, now, stampPtr(writer))
		if err != nil {
			s.citationRepairDiagnostic("failed", receipt, started, name, err.Error())
			return seam.PalaceCitationsRepairReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff,
				"The citation repair could not persist database "+name+"; databases before it were written.", "snapshot_save_failed")
		}
		crossChanged += changedCross
		receipt.Created, receipt.Removed, receipt.Dangling = receipt.Created+row.Created, receipt.Removed+row.Removed, receipt.Dangling+row.Dangling
		receipt.Databases = append(receipt.Databases, row)
	}
	if apply {
		pendingChanged := false
		for source, cause := range pending {
			pendingChanged = s.cite.set(source, cause, now) || pendingChanged
		}
		if crossChanged > 0 || pendingChanged {
			if crossChanged > 0 {
				revision, err := cross.nextRevision()
				if err != nil {
					return seam.PalaceCitationsRepairReceipt{}, err
				}
				cross.revision = revision
			}
			if err := s.commitCrosslinkStateLocked(cross); err != nil {
				s.citationRepairDiagnostic("failed", receipt, started, "", err.Error())
				return seam.PalaceCitationsRepairReceipt{}, graphError(seam.CodeCommitConflict, seam.PhaseCommit, seam.RetrySafeAfterBackoff,
					"The citation repair could not persist its crosslinks; same-database edges were written.", "catalog_save_failed")
			}
		}
		receipt.Applied = true
		s.kickCitationRetryLocked()
	}
	s.citationRepairDiagnostic(map[bool]string{true: "applied", false: "dry_run"}[apply], receipt, started, "", "")
	return receipt, nil
}

// repairCitationDatabaseLocked runs every memory of one database through the
// per-source step on a detached candidate, and checkpoints the candidate when
// applying and a same-database row changed. Cross rows go to cross.
func (s *Store) repairCitationDatabaseLocked(name string, load func(string) (*snapshotData, error), vocabulary map[string]bool,
	cross *crosslinkState, pending map[MemoryRef]string, apply bool, now time.Time, writer *seam.WriterStamp,
) (seam.PalaceCitationsRepairDatabase, int, error) {
	row := seam.PalaceCitationsRepairDatabase{Database: name}
	engine, err := load(name)
	if err != nil {
		row.Unavailable = true
		return row, 0, nil
	}
	candidate := cloneSnapshot(engine)
	ids := make([]int64, 0, len(candidate.Memories))
	for id, memory := range candidate.Memories {
		if memory != nil {
			ids = append(ids, id)
		}
	}
	sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
	localChanged, crossChanged := 0, 0
	for _, id := range ids {
		source := MemoryRef{Database: name, ID: id}
		plan := planCitationSource(source, candidate.Memories[id], vocabulary, candidate, load)
		localAdded, localRemoved := applyLocalCitationEdges(candidate, plan, now, writer)
		crossAdded, crossRemoved, crossErr := applyCrossCitationEdges(cross, plan, now, writer)
		if crossErr != nil {
			pending[source] = crossErr.Error()
		} else if len(plan.unavailable) > 0 {
			pending[source] = "target_database_unavailable"
		} else {
			pending[source] = ""
		}
		if len(plan.local)+len(plan.cross) > 0 {
			row.Sources++
		}
		localChanged += localAdded + localRemoved
		crossChanged += crossAdded + crossRemoved
		row.Created += localAdded + crossAdded
		row.Removed += localRemoved + crossRemoved
		row.Dangling += plan.dangling
		row.OutOfScope += plan.outOfScope
	}
	orphans := removeOrphanCrossCitations(cross, name, candidate)
	row.Removed += orphans
	crossChanged += orphans
	if !apply || localChanged == 0 {
		return row, crossChanged, nil
	}
	revision, err := nextGraphRevision(candidate)
	if err != nil {
		return row, crossChanged, err
	}
	candidate.GraphRevision = revision
	prior := s.engines[name]
	s.engines[name] = candidate
	if err := s.checkpointLocked(name, "citation_repair"); err != nil {
		s.engines[name] = prior
		return row, crossChanged, err
	}
	return row, crossChanged, nil
}

// RepairCitations lets the palace_citations family reach the store's repair
// through the citations service it already holds.
func (s *citationServiceImpl) RepairCitations(ctx context.Context, in seam.PalaceCitationsRepairRequest) (seam.PalaceCitationsRepairReceipt, error) {
	if repairer, ok := s.projection.source.(seam.PalaceCitationsRepairService); ok {
		return repairer.RepairCitations(ctx, in)
	}
	return seam.PalaceCitationsRepairReceipt{}, projectionUnavailable("Palace citation repair is unavailable on this host.", CauseProjectionUnavailable)
}

var _ seam.PalaceCitationsRepairService = (*Store)(nil)

// citationRepairDiagnostic is the backfill's receipt line.
func (s *Store) citationRepairDiagnostic(outcome string, receipt seam.PalaceCitationsRepairReceipt, started time.Time, database, cause string) {
	if s.log == nil {
		return
	}
	perDB := make([]string, 0, len(receipt.Databases))
	outOfScope := 0
	for _, row := range receipt.Databases {
		outOfScope += row.OutOfScope
		perDB = append(perDB, fmt.Sprintf("%s:sources=%d,created=%d,removed=%d,dangling=%d,out_of_scope=%d,unavailable=%t",
			row.Database, row.Sources, row.Created, row.Removed, row.Dangling, row.OutOfScope, row.Unavailable))
	}
	args := []any{"module", string(seam.ModulePalaceCitations), "operation", "citation_repair", "dry_run", receipt.DryRun,
		"applied", receipt.Applied, "created", receipt.Created, "removed", receipt.Removed, "dangling", receipt.Dangling,
		"out_of_scope", outOfScope, "databases", len(receipt.Databases), "per_database", perDB,
		"pending_sources", len(s.cite.pending), "duration_ms", time.Since(started).Milliseconds(), "outcome", outcome}
	if cause != "" {
		args = append(args, "failed_database", database, "cause", cause)
	}
	logOutcome(s.log, outcome, "palace citation repair", args...)
}
