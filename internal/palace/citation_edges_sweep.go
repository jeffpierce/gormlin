package palace

// citation_edges_sweep.go - the citation clean point and the sweep that
// repairs what a crash took with it.
//
// A memory write's citation crosslinks (and its pending row, when they do not
// land) go into the crosslink catalog file. If that file write fails and the
// process then ends, the pending row was only in memory. The memory itself is
// durable in its own journal, so nothing is lost for good: the catalog also
// records a clean point (catalogSnapshot.CitationCleanAt) - every memory write
// before it had its crosslink state on disk. Open re-plans the citation
// crosslinks of every memory written since that point, in the databases whose
// files changed since, and drops citation crosslinks whose source or target
// memory there is gone. It is the same idempotent per-source step a write
// runs, so a source that already landed changes nothing. If the sweep cannot
// finish (a database unreadable, the catalog unwritable) it stays owed: the
// persisted clean point does not move and the retry loop runs it again.
//
// An older catalog with no clean point starts clean at boot: memories written
// before this code existed are the explicit palace_citations repair's job.

import (
	"os"
	"path/filepath"
	"sort"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// citationSweepMargin widens the sweep window for clock steps and file time
// granularity; re-planning an extra source is harmless.
const citationSweepMargin = time.Minute

// adoptClean takes the loaded catalog's clean point; a sweep from it is owed.
func (c *citationRetryState) adoptClean(at time.Time) {
	c.settledAt, c.sweepFrom = at, at
}

// startClean gives a catalog without a clean point one at boot.
func (c *citationRetryState) startClean(now time.Time) {
	if c.settledAt.IsZero() {
		c.settledAt = now
	}
}

// settled records that a memory write at now has its crosslink state in this
// process (landed, or pending in c.pending).
func (c *citationRetryState) settled(now time.Time) {
	if now.After(c.settledAt) {
		c.settledAt = now
	}
}

// cleanPoint is what the catalog file persists. While a sweep is owed the old
// point stays, so a crash before the sweep lands runs it again on boot.
func (c *citationRetryState) cleanPoint() time.Time {
	if !c.sweepFrom.IsZero() {
		return c.sweepFrom
	}
	return c.settledAt
}

// sweepCitationsSinceLocked runs the owed sweep and returns the cause it is
// still owed for (empty when it landed or none was owed). trigger is "open"
// or "retry", for the receipt.
func (s *Store) sweepCitationsSinceLocked(trigger string) (cause, detail string) {
	from := s.cite.sweepFrom
	if from.IsZero() {
		return "", ""
	}
	started := time.Now()
	now := started.UTC()
	since := from.Add(-citationSweepMargin)
	vocabulary := s.citationVocabularyLocked()
	names := make([]string, 0, len(vocabulary))
	for name := range vocabulary {
		// A database whose files were not written after the clean point has
		// no write the catalog could have lost. The test is strict (no
		// margin): the margin only widens which memories a touched database
		// re-plans, so rebooting soon after a write is still idle.
		if s.citationDatabaseTouchedSince(name, from) {
			names = append(names, name)
		}
	}
	if len(names) == 0 {
		// Idle: nothing written since the clean point. No database is
		// loaded and the catalog is not rewritten; the persisted point is
		// already right.
		s.cite.sweepFrom = time.Time{}
		if s.log != nil {
			s.log.Info("palace citation edges sweep", "module", string(seam.ModulePalaceCitations), "operation", "citation_edges_sweep",
				"receipt", true, "trigger", trigger, "clean_point", from.Format(time.RFC3339Nano), "databases_scanned", 0,
				"pending_sources", len(s.cite.pending), "edge_write_outcome", "idle", "catalog_written", false,
				"duration_ms", time.Since(started).Milliseconds())
		}
		return "", ""
	}
	sort.Strings(names)
	cross, err := s.crosslinkStateLocked().clone()
	if err != nil {
		return "metadata_detach_unsupported", err.Error()
	}
	writer := seam.WriterStamp{Kind: seam.WriterKindHostAPI, OperationID: "palace.citation_edges_sweep"}
	load := s.citationLoaderLocked("", nil)
	scanned, sources, added, removed := 0, 0, 0, 0
	pending := map[MemoryRef]string{}
	for _, name := range names {
		engine, loadErr := load(name)
		if loadErr != nil {
			if cause == "" {
				cause, detail = "source_database_unavailable", name+": "+loadErr.Error()
			}
			continue
		}
		scanned++
		ids := make([]int64, 0)
		for id, memory := range engine.Memories {
			if memory != nil && !memory.UpdatedAt.Before(since) {
				ids = append(ids, id)
			}
		}
		sort.Slice(ids, func(i, j int) bool { return ids[i] < ids[j] })
		for _, id := range ids {
			source := MemoryRef{Database: name, ID: id}
			plan := planCitationSource(source, engine.Memories[id], vocabulary, engine, load)
			a, r, crossErr := applyCrossCitationEdges(cross, plan, now, &writer)
			sources, added, removed = sources+1, added+a, removed+r
			switch {
			case crossErr != nil:
				pending[source] = crossErr.Error()
			case len(plan.unavailable) > 0:
				pending[source] = "target_database_unavailable"
			default:
				pending[source] = ""
			}
		}
		removed += removeOrphanCrossCitations(cross, name, engine)
	}
	pendingChanged := false
	for source, rowCause := range pending {
		pendingChanged = s.cite.set(source, rowCause, now) || pendingChanged
	}
	// The persisted clean point advances only when the whole sweep landed.
	// With no row changed it is saved alone only when some database file
	// changed since the old point (scanned > 0): with none changed the old
	// point is exactly as good, the next sweep from it again reads nothing,
	// (an idle boot already returned above without loading or writing). What did land for the
	// readable databases is kept either way.
	complete := cause == ""
	if complete {
		s.cite.sweepFrom = time.Time{}
		// Every write before this instant ran under s.mu and was swept. It
		// is taken after the loads, so a journal compacted by a load above
		// does not make the next boot look written.
		s.cite.settled(time.Now().UTC())
	}
	written, catalogWritten := true, false
	if added+removed > 0 {
		if revision, revErr := cross.nextRevision(); revErr != nil {
			cause, detail, written = errorCause(revErr), revErr.Error(), false
		} else {
			cross.revision = revision
		}
	}
	if written && (added+removed > 0 || pendingChanged) {
		if commitErr := s.commitCrosslinkStateLocked(cross); commitErr != nil {
			cause, detail, written = "catalog_save_failed", commitErr.Error(), false
		} else {
			catalogWritten = true
		}
	} else if written && complete && scanned > 0 {
		// No row changed: persist the advanced clean point alone, from the
		// live crosslink state (nothing to swap in).
		if saveErr := s.saveCatalogLocked(); saveErr != nil {
			cause, detail = "catalog_save_failed", saveErr.Error()
		} else {
			catalogWritten = true
		}
	}
	if !written {
		added, removed = 0, 0
	}
	outcome := "unchanged"
	switch {
	case cause != "":
		outcome = "pending"
		s.cite.sweepFrom = from
	case added+removed > 0:
		outcome = "applied"
	}
	if s.log != nil {
		s.log.Info("palace citation edges sweep", "module", string(seam.ModulePalaceCitations), "operation", "citation_edges_sweep",
			"receipt", true, "trigger", trigger, "clean_point", from.Format(time.RFC3339Nano), "databases_scanned", scanned,
			"sources", sources, "citations_added", added, "citations_removed", removed, "pending_sources", len(s.cite.pending),
			"edge_write_outcome", outcome, "clean_point_after", s.cite.cleanPoint().Format(time.RFC3339Nano), "catalog_written", catalogWritten, "cause", cause, "error", detail, "duration_ms", time.Since(started).Milliseconds())
	}
	return cause, detail
}

// citationDatabaseTouchedSince reports whether the database's snapshot or
// journal file was written at or after since. A missing file is untouched.
func (s *Store) citationDatabaseTouchedSince(name string, since time.Time) bool {
	for _, path := range []string{filepath.Join(s.dir, name+".gob"), journalPath(s.dir, name)} {
		if info, err := os.Stat(path); err == nil && !info.ModTime().Before(since) {
			return true
		}
	}
	return false
}
