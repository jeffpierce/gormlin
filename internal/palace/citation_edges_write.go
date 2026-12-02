package palace

// citation_edges_write.go - a memory write maintains the stored citation edges
// of the memory it writes (or deletes). Gormlin-native; behavior reference is
// the quarry's MemoryWritten/reconcileCitationDelta (see citation_edges_plan.go).
//
// Two halves, both under the Store lock of the memory write:
//   - stage, before the write persists: same-database rows are applied to the
//     candidate snapshot and ride in the memory's own journal frame (or its
//     checkpoint), so they can never be lost apart from the memory.
//   - settle, after the write persisted: cross-database rows are one crosslink
//     catalog write. If a cited database cannot be read, or that write fails,
//     the source is recorded pending (durably whenever the catalog file is
//     writable) and citation_edges_retry.go retries it until it lands. The
//     memory write itself never fails for a citation edge.

import (
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationStage carries what stage planned and did into settle.
type citationStage struct {
	plan                     citationSourcePlan
	localAdded, localRemoved int
}

// stageCitationEdgesLocked plans the written memory's citation edges and
// applies the same-database part to candidate. prior is the database before
// this write, used to count the rows a delete removed. The frame is nil when
// no same-database row changes. ownEdges, when set, runs before any edge row
// is written: a copy-on-write candidate (engine_cow.go) takes its own edge
// indexes then, and a write that cites nothing leaves them shared.
func (s *Store) stageCitationEdgesLocked(database string, prior, candidate *snapshotData, id int64, now time.Time, writer seam.WriterStamp, ownEdges func()) (citationStage, *citationEdgeFrame, error) {
	source := MemoryRef{Database: database, ID: id}
	memory := candidate.Memories[id]
	stage := citationStage{plan: planCitationSource(source, memory, s.citationVocabularyLocked(), candidate, s.citationLoaderLocked(database, candidate))}
	if memory == nil && prior != nil {
		// A delete already dropped every row touching the memory
		// (deleteMemoryEdges); report the citation rows it took with it.
		stage.localRemoved = len(citationOutEdges(prior, id))
		return stage, nil, nil
	}
	if ownEdges != nil && (len(stage.plan.local) > 0 || hasCitationOutEdge(candidate, id)) {
		ownEdges()
	}
	stage.localAdded, stage.localRemoved = applyLocalCitationEdges(candidate, stage.plan, now, stampPtr(writer))
	if stage.localAdded+stage.localRemoved == 0 {
		return stage, nil, nil
	}
	revision, err := nextGraphRevision(candidate)
	if err != nil {
		return stage, nil, err
	}
	candidate.GraphRevision = revision
	return stage, &citationEdgeFrame{SourceID: id, Edges: citationOutEdges(candidate, id)}, nil
}

// hasCitationOutEdge reports whether id has a stored citation row, which
// applyLocalCitationEdges may drop.
func hasCitationOutEdge(engine *snapshotData, id int64) bool {
	for _, edge := range engine.OutEdges[id] {
		if isCitationEdge(edge) && edge.SourceID == id {
			return true
		}
	}
	return false
}

// settleCitationEdgesLocked writes the cross-database part after the memory
// persisted, logs the per-write receipt and returns the reply's outcome.
func (s *Store) settleCitationEdgesLocked(commandID, action string, stage citationStage, writer seam.WriterStamp, now time.Time) *seam.PalaceCitationEdgeOutcome {
	s.cite.settled(now) // the catalog write below carries this write's state and the clean point with it
	crossAdded, crossRemoved, cause, detail := s.writeCrossCitationsLocked(stage.plan, stampPtr(writer), now)
	out := citationOutcome(stage.plan, stage.localAdded+crossAdded, stage.localRemoved+crossRemoved, cause)
	s.citationEdgeDiagnostic("citation_edges_write", commandID, action, stage.plan, out, detail,
		"local_added", stage.localAdded, "local_removed", stage.localRemoved, "cross_added", crossAdded, "cross_removed", crossRemoved)
	s.kickCitationRetryLocked()
	return &out
}

func citationOutcome(plan citationSourcePlan, added, removed int, cause string) seam.PalaceCitationEdgeOutcome {
	out := seam.PalaceCitationEdgeOutcome{Added: added, Removed: removed, Dangling: plan.dangling, OutOfScope: plan.outOfScope, Cause: cause}
	switch {
	case cause != "":
		out.Outcome = seam.PalaceCitationEdgesPending
	case added+removed > 0:
		out.Outcome = seam.PalaceCitationEdgesApplied
	default:
		out.Outcome = seam.PalaceCitationEdgesUnchanged
	}
	return out
}

// writeCrossCitationsLocked makes the source's citation crosslinks match the
// plan in one catalog write and records or clears its pending follow-up in
// that same write. cause is empty when nothing is left pending; detail is the
// underlying error text for the log.
func (s *Store) writeCrossCitationsLocked(plan citationSourcePlan, writer *seam.WriterStamp, now time.Time) (added, removed int, cause, detail string) {
	if len(plan.unavailable) > 0 {
		cause = "target_database_unavailable"
		for _, name := range sortedCitationKeys(plan.unavailable) {
			detail = name + ": " + plan.unavailable[name]
			break
		}
	}
	if cause == "" && len(plan.cross) == 0 && !s.citationCrossRowsFor(plan) {
		// Nothing to add or remove: skip the catalog clone (Store.Set on
		// browser history and bookmarks writes often and rarely cites).
		if _, pending := s.cite.pending[plan.source]; !pending {
			return 0, 0, "", ""
		}
	}
	candidate, err := s.crosslinkStateLocked().clone()
	if err != nil {
		s.cite.set(plan.source, "metadata_detach_unsupported", now)
		return 0, 0, "metadata_detach_unsupported", err.Error()
	}
	added, removed, err = applyCrossCitationEdges(candidate, plan, now, writer)
	if err != nil {
		cause, detail = err.Error(), "the crosslink capacity bound was reached"
	}
	pendingChanged := s.cite.set(plan.source, cause, now)
	if added+removed == 0 && !pendingChanged {
		return 0, 0, cause, detail
	}
	if added+removed > 0 {
		revision, revErr := candidate.nextRevision()
		if revErr != nil {
			s.cite.set(plan.source, errorCause(revErr), now)
			return 0, 0, errorCause(revErr), revErr.Error()
		}
		candidate.revision = revision
	}
	if err := s.commitCrosslinkStateLocked(candidate); err != nil {
		s.cite.set(plan.source, "catalog_save_failed", now)
		return 0, 0, "catalog_save_failed", err.Error()
	}
	return added, removed, cause, detail
}

// citationCrossRowsFor reports whether a stored citation crosslink is the
// source's (or, for a deleted source, points at it): the rows
// applyCrossCitationEdges could remove.
func (s *Store) citationCrossRowsFor(plan citationSourcePlan) bool {
	src := plan.source
	for _, edge := range s.crosslinkStateLocked().edges {
		if !isCitationCrosslink(edge) {
			continue
		}
		if edge.SourceDB == src.Database && edge.SourceID == src.ID || plan.deleted && edge.TargetDB == src.Database && edge.TargetID == src.ID {
			return true
		}
	}
	return false
}

// citationVocabularyLocked is every catalogued name: an edge is a store fact,
// so the write path is not narrowed by any caller's read visibility.
func (s *Store) citationVocabularyLocked() map[string]bool {
	vocabulary := make(map[string]bool, len(s.catalog))
	for name := range s.catalog {
		vocabulary[name] = true
	}
	return vocabulary
}

// citationLoaderLocked reads each cited database at most once per operation.
// own answers for the source database itself without a read.
func (s *Store) citationLoaderLocked(own string, ownEngine *snapshotData) func(string) (*snapshotData, error) {
	loaded := map[string]*snapshotData{}
	failed := map[string]error{}
	if ownEngine != nil {
		loaded[own] = ownEngine
	}
	return func(name string) (*snapshotData, error) {
		if engine, ok := loaded[name]; ok {
			return engine, nil
		}
		if err, ok := failed[name]; ok {
			return nil, err
		}
		engine, err := s.readExistingEngineLocked(name)
		if err != nil {
			failed[name] = err
			return nil, err
		}
		loaded[name] = engine
		return engine, nil
	}
}

// citationEdgeDiagnostic is the palace.citations receipt for one source's
// citation edge write (operation citation_edges_write or citation_edges_retry).
func (s *Store) citationEdgeDiagnostic(operation, commandID, action string, plan citationSourcePlan, out seam.PalaceCitationEdgeOutcome, detail string, extra ...any) {
	if s == nil || s.log == nil {
		return
	}
	args := []any{"module", string(seam.ModulePalaceCitations), "operation", operation, "receipt", true,
		"command_id", commandID, "database", plan.source.Database, "memory_id", plan.source.ID, "action", action,
		"citations_added", out.Added, "citations_removed", out.Removed, "dangling", out.Dangling,
		"out_of_scope", out.OutOfScope, "edge_write_outcome", out.Outcome, "cause", out.Cause, "error", detail,
		"unavailable_databases", sortedCitationKeys(plan.unavailable), "pending_sources", len(s.cite.pending)}
	s.log.Info("palace citation edges", append(args, extra...)...)
}

func sortedCitationKeys(values map[string]string) []string {
	keys := make([]string, 0, len(values))
	for key := range values {
		keys = append(keys, key)
	}
	sort.Strings(keys)
	return keys
}
