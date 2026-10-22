// no provenance header — W-native. Sole authoritative wire definition for
// gormlin.palace.citations.query.v1 and the palace_citations tool actions
// forward, backlinks, stats and drift (contracts/catalog/palace-citations.v1.md,
// "Wire shape"). internal/palace's citation projection is the only
// implementation; nothing outside internal/palace ever sees a View, ViewSet or
// Generation, so provenance crosses this boundary only as the
// {database, digest, sequence} triples below.
package seam

import "context"

// PalaceCitationsService answers the citation projection's four query
// actions. It is a query, never a command: the projection writes nothing, so
// there is no mutate schema and no receipt.
type PalaceCitationsService interface {
	QueryCitations(context.Context, PalaceCitationsQuery) (PalaceCitationsReply, error)
}

// PalaceCitationsQuery names the request. Databases is the explicit scope —
// at most 16 catalogued names, no wildcard, no implicit default — and is what
// gets read; a citation to a catalogued database outside this list is
// reported out_of_scope rather than resolved or dangling. Database/MemoryID
// name the one memory a forward or backlinks read is about; Database must be
// one of Databases for forward, and is the target's database for backlinks.
type PalaceCitationsQuery struct {
	Action          string   `json:"action"` // "forward", "backlinks", "stats" or "drift"
	Databases       []string `json:"databases"`
	Database        string   `json:"database,omitempty"`
	MemoryID        int64    `json:"memory_id,omitempty"`
	IncludeArchived bool     `json:"include_archived"`
	Limit           int      `json:"limit,omitempty"`
}

// PalaceCitationsRef is one memory reference on the wire: the same identity
// MemoryRef names internally, in its "<database>:<id>" form's two fields.
type PalaceCitationsRef struct {
	Database string `json:"database"`
	ID       int64  `json:"id"`
}

// PalaceCitationsPosting is one citation posting, Source cites Target.
// Resolved names whether Target currently exists; it is always false for a
// dangling or an out-of-scope reference, because an out-of-scope target's
// existence was never read.
type PalaceCitationsPosting struct {
	Source   PalaceCitationsRef `json:"source"`
	Target   PalaceCitationsRef `json:"target"`
	Resolved bool               `json:"resolved"`
}

// PalaceCitationsGeneration is one database's provenance, copied out of an
// internal/palace Generation rather than handed across as one — a View,
// ViewSet or Generation never leaves internal/palace.
type PalaceCitationsGeneration struct {
	Database string `json:"database"`
	Sequence uint64 `json:"sequence"`
	Digest   string `json:"digest"`
}

// PalaceCitationsStats is the maintenance-facing summary
// (contracts/catalog/palace-citations.v1.md, "Wire shape"). Quarantined is
// typed, not a count: "not-observed" in v1, because no W subsystem observes
// citation-class quarantine yet (ruling 36) and a zero would assert a clean
// audit nobody ran.
type PalaceCitationsStats struct {
	Sources         int    `json:"sources"`
	Targets         int    `json:"targets"`
	Postings        int    `json:"postings"`
	CrossDB         int    `json:"cross_db"`
	Dangling        int    `json:"dangling"`
	OutOfScope      int    `json:"out_of_scope"`
	SelfRefsSkipped int    `json:"self_refs_skipped"`
	ArchivedSources int    `json:"archived_sources"`
	Quarantined     string `json:"quarantined"`
}

// PalaceCitationsDrift is one desired-versus-stored reconciliation result.
// Database is "" for the cross-database drift. Applied is always false: the
// projection never writes, so a repair is a separate, byte-owning contract.
// StoredUnavailable is true only when the projection source does not expose
// the crosslink row reader. An unavailable capability is never treated as an
// empty stored set; read failures from an available reader are errors.
type PalaceCitationsDrift struct {
	Database          string                   `json:"database"`
	Missing           []PalaceCitationsPosting `json:"missing"`
	Extra             []PalaceCitationsPosting `json:"extra"`
	Quarantined       string                   `json:"quarantined"`
	Applied           bool                     `json:"applied"`
	StoredUnavailable bool                     `json:"stored_unavailable,omitempty"`
}

// PalaceCitationsReply is the one reply shape for all four actions; only the
// field(s) naming the requested action are populated. Drift carries one entry
// per requested database plus one entry with Database == "" for the cross-
// database drift, rather than collapsing them into one summary: a repair
// (owned elsewhere, later) needs to know which database each Missing/Extra
// posting belongs to. Every reply carries its exact scope and the Generation
// of each database it was computed from, so a scoped answer is never read as
// a palace-wide one, and marks its payload untrusted_data because postings
// are derived from memory text.
type PalaceCitationsReply struct {
	Action       string                      `json:"action"`
	Forward      []PalaceCitationsPosting    `json:"forward,omitempty"`
	Backlinks    []PalaceCitationsPosting    `json:"backlinks,omitempty"`
	VisibleTotal int                         `json:"visible_total,omitempty"`
	Stats        *PalaceCitationsStats       `json:"stats,omitempty"`
	Drift        []PalaceCitationsDrift      `json:"drift,omitempty"`
	Scope        []string                    `json:"scope"`
	Freshness    string                      `json:"freshness"`
	Generations  []PalaceCitationsGeneration `json:"generations"`
	// CrosslinkRevision is present on drift replies when the stored crosslink
	// rows were read. It is a separately observed stamp, not an atomic join with
	// the per-database Generations.
	CrosslinkRevision *uint64 `json:"crosslink_revision,omitempty"`
	UntrustedData     bool    `json:"untrusted_data"`
}
