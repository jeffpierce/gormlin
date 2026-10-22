package seam

// palace_crosslink_query.go — the canonical wire and port for the crosslink
// READ surface: gormlin.palace.crosslink.query.v1 and
// gormlin.palace.crosslink.follow.v1 (contracts/catalog/palace-port-manifest.v1.md
// row 302, split from palace_crosslink.go at a type boundary for CLAUDE.md's
// 300-line bound; that file's header governs both halves).
//
// W-native; no quarry provenance. Reference only: the quarry's
// internal/palace/dbmanager_cross.go ListCrossDBEdges answers one flat row list
// with no endpoint resolution, no Generation set and no revision, so nothing
// here is a port.
//
// contracts/catalog/palace-crosslink.v1.md "Query, follow and face" is the
// authority. Two rules are visible in the shapes below and are the reason this
// is not one reply type:
//
//   - Query reads rows only. It names one explicit catalogued database and one
//     positive memory id, returns rows where that pair is source or target, and
//     resolves no foreign endpoint — so it carries the crosslink revision and
//     no Generation set, because it read no database snapshot beyond the one it
//     was given.
//   - Follow resolves foreign endpoints through a ViewSet of at most 16
//     EXPLICITLY NAMED databases and never enumerates the catalog (r52). It
//     therefore carries every Generation it was computed from AND the crosslink
//     revision. An endpoint whose database the caller did not name is reported
//     out_of_scope, not missing: "not asked for" and "not there" are different
//     facts and a consumer must not read one as the other.
//
// Strict decoding (unknown and trailing fields rejected) is the bridge and tool
// decoder's job at the boundary that reads these shapes; the types themselves
// state the exact field set those decoders admit.

import "context"

// PalaceCrosslinkQueryService is the crosslink read half. The Palace-side
// implementation is internal/palace/crosslink_query.go and its splits; there is
// no second reader and no SQLite graph mirror.
type PalaceCrosslinkQueryService interface {
	QueryCrosslinks(context.Context, PalaceCrosslinkQuery) (PalaceCrosslinkPage, error)
	FollowCrosslinks(context.Context, PalaceCrosslinkFollow) (PalaceCrosslinkFollowPage, error)
}

// PalaceCrosslinkQuery is gormlin.palace.crosslink.query.v1's request. Limit 0
// means the default (25); the implementation bounds it to 100 and refuses a
// larger one rather than trimming silently.
type PalaceCrosslinkQuery struct {
	Database string `json:"database"`
	MemoryID int64  `json:"memory_id"`
	Offset   int    `json:"offset"`
	Limit    int    `json:"limit"`
}

// PalaceCrosslinkFollow is gormlin.palace.crosslink.follow.v1's request.
// Databases is the explicit ViewSet scope — at most 16 names, never implied
// from the catalog — and an endpoint database absent from it is reported
// out_of_scope rather than resolved.
type PalaceCrosslinkFollow struct {
	Database  string   `json:"database"`
	MemoryID  int64    `json:"memory_id"`
	Databases []string `json:"databases"`
	Offset    int      `json:"offset"`
	Limit     int      `json:"limit"`
}

// PalaceCrosslinkGeneration is one member of the Generation set a cross-database
// conclusion carries (ruling 6: the crosslink revision is reported beside this
// set and never as a field on a Generation).
type PalaceCrosslinkGeneration struct {
	Database string `json:"database"`
	Sequence uint64 `json:"sequence"`
	Digest   string `json:"digest"`
}

// PalaceCrosslinkEndpoint is one end of a crosslink row.
//
// Node is the canonical node identity `<database>/memory/<decimal id>` — prime's
// phase-2c ruling 54 — so every surface names a node the one way.
//
// The three absence facts are deliberately separate and never collapsed:
// Resolved says a snapshot was read for this endpoint at all; OutOfScope says
// the caller did not name this endpoint's database, so nothing was read;
// Missing says the endpoint's database WAS read and the memory is not in it — a
// dangling crosslink, presented with no invented content and repaired only by
// an explicit unlink.
type PalaceCrosslinkEndpoint struct {
	Database   string `json:"database"`
	MemoryID   int64  `json:"memory_id"`
	Node       string `json:"node"`
	Subject    string `json:"subject,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	Archived   bool   `json:"archived,omitempty"`
	Resolved   bool   `json:"resolved"`
	OutOfScope bool   `json:"out_of_scope,omitempty"`
	Missing    bool   `json:"missing,omitempty"`
}

// PalaceCrosslinkRow is one durable cross-database edge on the wire.
//
// ID is the stored provenance handle, never an address a caller may query by.
// Strength is the exact stored number. Confidence is the type seam's lifted
// value and StoredStrength is present only when the lift clamped a stored
// strength above 1 to confidence 1 (ruling 22), so the original number stays
// recoverable from the row without re-reading storage.
//
// Class carries both the stored number and its name because the enum stays OPEN
// at the storage boundary: an unknown or zero stored class is reported with its
// value and the name "unknown"/"unclassified", never parsed into a semantic
// claim.
type PalaceCrosslinkRow struct {
	ID             int64                   `json:"id"`
	Source         PalaceCrosslinkEndpoint `json:"source"`
	Target         PalaceCrosslinkEndpoint `json:"target"`
	RelationType   string                  `json:"relation_type"`
	Class          int                     `json:"class"`
	ClassName      string                  `json:"class_name"`
	Strength       float64                 `json:"strength"`
	Confidence     float64                 `json:"confidence"`
	StoredStrength *float64                `json:"stored_strength,omitempty"`
	CreatedAt      string                  `json:"created_at"`
	CreatedBy      string                  `json:"created_by"`
	Bidirectional  bool                    `json:"bidirectional"`
	// AuthoredBy preserves the trusted author separately from CreatedBy's
	// legacy classification tag. Missing historical stamps stay explicit.
	AuthoredBy *WrittenBy `json:"authored_by,omitempty"`
}

// PalaceCrosslinkPage is gormlin.palace.crosslink.query.v1's reply. Total is the
// exact matching row count before paging, so a consumer never infers
// completeness from a short page.
type PalaceCrosslinkPage struct {
	Database          string               `json:"database"`
	MemoryID          int64                `json:"memory_id"`
	CrosslinkRevision uint64               `json:"crosslink_revision"`
	Rows              []PalaceCrosslinkRow `json:"rows"`
	Total             int                  `json:"total"`
	Offset            int                  `json:"offset"`
	Limit             int                  `json:"limit"`
	ObservedAt        string               `json:"observed_at"`
	UntrustedData     bool                 `json:"untrusted_data"`
}

// PalaceCrosslinkFollowPage is gormlin.palace.crosslink.follow.v1's reply. It
// carries the whole Generation set it was computed from plus the crosslink
// revision, because a cross-database conclusion is only as fresh as its stalest
// member and the revision lives in the catalog file rather than on any
// Generation.
type PalaceCrosslinkFollowPage struct {
	Database          string                      `json:"database"`
	MemoryID          int64                       `json:"memory_id"`
	Scope             []string                    `json:"scope"`
	CrosslinkRevision uint64                      `json:"crosslink_revision"`
	Generations       []PalaceCrosslinkGeneration `json:"generations"`
	Freshness         string                      `json:"freshness"`
	Rows              []PalaceCrosslinkRow        `json:"rows"`
	Total             int                         `json:"total"`
	Offset            int                         `json:"offset"`
	Limit             int                         `json:"limit"`
	ObservedAt        string                      `json:"observed_at"`
	UntrustedData     bool                        `json:"untrusted_data"`
}
