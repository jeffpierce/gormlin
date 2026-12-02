// Gormlin-native; nothing ported. Sole authoritative wire definition for
// gormlin.palace.citations.query.v1 and the palace_citations tool actions
// forward, backlinks, stats, drift and dangling. internal/palace's citation projection is the only
// implementation; nothing outside internal/palace ever sees a View, ViewSet or
// Generation, so provenance crosses this boundary only as the
// {database, digest, sequence} triples below.
package seam

import "context"

// PalaceCitationsService answers the citation projection's read-only
// actions. It is a query, never a command: the projection writes nothing, so
// there is no mutate schema and no receipt.
type PalaceCitationsService interface {
	QueryCitations(context.Context, PalaceCitationsQuery) (PalaceCitationsReply, error)
}

// PalaceCitationsQuery names the request. Databases is the explicit scope —
// at most 256 catalogued names, no wildcard, no implicit default — and is what
// gets read; a citation to a catalogued database outside this list is
// reported out_of_scope rather than resolved or dangling. Database/MemoryID
// name the one memory a forward or backlinks read is about; Database must be
// one of Databases for forward, and is the target's database for backlinks.
// Cursor continues a page from the same action, scope, options and projection.
type PalaceCitationsQuery struct {
	Action          string   `json:"action"` // "forward", "backlinks", "stats", "drift" or "dangling"
	Databases       []string `json:"databases"`
	Database        string   `json:"database,omitempty"`
	MemoryID        int64    `json:"memory_id,omitempty"`
	IncludeArchived bool     `json:"include_archived"`
	Limit           int      `json:"limit,omitempty"`
	Cursor          string   `json:"cursor,omitempty"`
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
// existence was never read. Resolution distinguishes that unknown from a
// dangling target; consumers should use it rather than interpreting Resolved
// alone when the target lies outside the scope.
type PalaceCitationsPosting struct {
	Source     PalaceCitationsRef `json:"source"`
	Target     PalaceCitationsRef `json:"target"`
	Resolved   bool               `json:"resolved"`
	Resolution string             `json:"resolution"`
}

// PalaceCitationsGeneration is one database's provenance, copied out of an
// internal/palace Generation rather than handed across as one — a View,
// ViewSet or Generation never leaves internal/palace.
type PalaceCitationsGeneration struct {
	Database string `json:"database"`
	Sequence uint64 `json:"sequence"`
	Digest   string `json:"digest"`
}

// PalaceCitationsStats is the maintenance-facing summary.
// Quarantined is typed, not a count: "not-observed" in v1, because no Gormlin
// subsystem observes citation-class quarantine yet and a zero would assert a clean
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
// the crosslink row reader. MissingTotal and ExtraTotal count all differences
// sourced in this database (including cross-database differences), not just
// this page. The empty-database row lists and counts all cross-database
// differences separately; do not add it to the database totals. If crosslink
// storage is unavailable, the total only covers the observed local rows.
type PalaceCitationsDrift struct {
	Database          string                   `json:"database"`
	Missing           []PalaceCitationsPosting `json:"missing"`
	Extra             []PalaceCitationsPosting `json:"extra"`
	MissingTotal      int                      `json:"missing_total"`
	ExtraTotal        int                      `json:"extra_total"`
	Quarantined       string                   `json:"quarantined"`
	Applied           bool                     `json:"applied"`
	StoredUnavailable bool                     `json:"stored_unavailable,omitempty"`
}

// PalaceCitationsReply is the one reply shape for the read actions; only the
// field(s) naming the requested action are populated. Drift carries one entry
// per requested database plus one entry with Database == "" for the cross-
// database drift, rather than collapsing them into one summary: a repair
// (owned elsewhere, later) needs to know which database each Missing/Extra
// posting belongs to. Every reply carries its exact scope and the Generation
// of each database it was computed from, so a scoped answer is never read as
// a palace-wide one. NextCursor is empty on the final page. Dangling
// lists source-to-target postings only when the target was checked and missing.
type PalaceCitationsReply struct {
	Action     string                   `json:"action"`
	Forward    []PalaceCitationsPosting `json:"forward,omitempty"`
	Backlinks  []PalaceCitationsPosting `json:"backlinks,omitempty"`
	Dangling   []PalaceCitationsPosting `json:"dangling,omitempty"`
	NextCursor string                   `json:"next_cursor,omitempty"`
	// OutOfScope counts unchecked postings on every dangling page, including zero.
	OutOfScope *int `json:"out_of_scope,omitempty"`
	// VisibleTotal counts all postings (or all drift differences) for the request.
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
}
