package seam

// palace_bootstrap.go — canonical wire types for scoped Palace bootstrap.
//
// W-native file; no quarry provenance header (contracts/catalog/
// palace-port-manifest.v1.md, palace-scoped-bootstrap.v1.md section, row 4).
// contracts/catalog/palace-scoped-bootstrap.v1.md is the authoritative rule
// set. PalaceBootstrapService.Bootstrap is a query, not a command: no
// command_id, no CAS fence, no durable receipt, because it writes nothing.
// The bridge query gormlin.palace.bootstrap.v1 and the agent tool
// palace_bootstrap action bootstrap both call this same service (wiring is
// out of this leaf's manifest row).
//
// No View, ViewSet or Generation crosses out of internal/palace (ruling 8).
// Provenance leaves internal/palace only as the copied, borrow-free form
// PalaceBootstrapProvenance {database, digest, sequence} — never a handle.

import "context"

// Limits and bounds palace-scoped-bootstrap.v1.md states in its own text:
// "session_limit default 3, project_limit 6, recent_limit 6, context_limit 3,
// each 0..25" and the memory operator's content-range bound reused for the
// handoff body, "max_bytes default and maximum 65536".
const (
	PalaceBootstrapDefaultSessionLimit = 3
	PalaceBootstrapDefaultProjectLimit = 6
	PalaceBootstrapDefaultRecentLimit  = 6
	PalaceBootstrapDefaultContextLimit = 3
	PalaceBootstrapMaxRoleLimit        = 25
	PalaceBootstrapMaxHandoffBytes     = 65536
)

// PalaceBootstrapService is the shared operator/tool face of scoped bootstrap.
// A single call, no delegated recall arm (ruling 25).
type PalaceBootstrapService interface {
	Bootstrap(context.Context, PalaceBootstrapRequest) (PalaceBootstrapResponse, error)
}

// PalaceBootstrapScope names the six roles a bootstrap call reads. Every
// field is a whole catalog-qualified database name; nothing here concatenates
// a stem. The quarry's legacy single-stem derivation and its personal-role
// identity fallback are not carried (r52; palace-scoped-bootstrap.v1.md).
type PalaceBootstrapScope struct {
	Personal string `json:"personal,omitempty"`
	Shared   string `json:"shared,omitempty"`
	About    string `json:"about,omitempty"`
	Project  string `json:"project,omitempty"`
	Sessions string `json:"sessions,omitempty"`
	Handoff  string `json:"handoff,omitempty"`
}

// PalaceBootstrapRequest is the whole input. Routing has exactly two ways in
// and they compose: Profile supplies the baseline, Scope overrides individual
// roles, explicit always wins. Naming neither is a refusal, never a derived
// default. The four limit fields are pointers so an explicit 0 (meaning "no
// entries from this arm") is distinguishable from "not supplied" (meaning
// "use the contract default"); both are valid inside 0..25.
type PalaceBootstrapRequest struct {
	Profile      string                `json:"profile,omitempty"`
	Scope        *PalaceBootstrapScope `json:"scope,omitempty"`
	SessionLimit *int                  `json:"session_limit,omitempty"`
	ProjectLimit *int                  `json:"project_limit,omitempty"`
	RecentLimit  *int                  `json:"recent_limit,omitempty"`
	ContextLimit *int                  `json:"context_limit,omitempty"`
}

// PalaceBootstrapProvenance is the copied, borrow-free per-role provenance
// ruling 8 requires in place of a View: the database, its Generation digest
// and sequence at the instant that one role was read. Roles are read at
// separate instants; a bootstrap answer is not a cross-database snapshot.
type PalaceBootstrapProvenance struct {
	Database string `json:"database"`
	Digest   string `json:"digest"`
	Sequence uint64 `json:"sequence"`
}

// PalaceBootstrapRoleStatus reports what happened for one named role. A role
// whose database could not be read is information, not a request: Available
// is false, Notice names the role, the database and the cause, and the
// overall response is marked incomplete. Never an empty arm presented as
// success.
type PalaceBootstrapRoleStatus struct {
	Role       string                     `json:"role"`
	Database   string                     `json:"database,omitempty"`
	Available  bool                       `json:"available"`
	Provenance *PalaceBootstrapProvenance `json:"provenance,omitempty"`
	Notice     string                     `json:"notice,omitempty"`
}

// PalaceBootstrapStub is the compact projection bootstrap returns for every
// entry except the latest handoff: id, subject, one timestamp (only one of
// CreatedAt/UpdatedAt is ever set, so only one appears on the wire) and
// memory_type where the arm's entries differ in kind.
type PalaceBootstrapStub struct {
	ID         int64  `json:"id"`
	Subject    string `json:"subject"`
	CreatedAt  string `json:"created_at,omitempty"`
	UpdatedAt  string `json:"updated_at,omitempty"`
	MemoryType string `json:"memory_type,omitempty"`
	// WrittenBy is the memory's last writer (output provenance only).
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}

// PalaceBootstrapContentRange is the memory operator's content-range
// vocabulary (palace-memory-operator.v1.md), reused rather than a second one:
// offset_bytes, max_bytes, total_bytes, returned_bytes, next_offset,
// complete, eof and the full-content sha256. A partial body is always marked
// Partial. Further pages are chased through palace_memory get, not through a
// second bootstrap call.
type PalaceBootstrapContentRange struct {
	OffsetBytes   int    `json:"offset_bytes"`
	MaxBytes      int    `json:"max_bytes"`
	TotalBytes    int    `json:"total_bytes"`
	ReturnedBytes int    `json:"returned_bytes"`
	NextOffset    int    `json:"next_offset"`
	Complete      bool   `json:"complete"`
	EOF           bool   `json:"eof"`
	Partial       bool   `json:"partial"`
	SHA256        string `json:"sha256"`
}

// PalaceBootstrapHandoff is the one entry returned at full (or bounded)
// content, because it is written to be read whole.
type PalaceBootstrapHandoff struct {
	ID        int64                       `json:"id"`
	Subject   string                      `json:"subject"`
	CreatedAt string                      `json:"created_at"`
	Content   string                      `json:"content"`
	Range     PalaceBootstrapContentRange `json:"range"`
	// WrittenBy is the handoff memory's last writer (output provenance only).
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}

// PalaceBootstrapResponse is the whole orientation payload. Scope echoes the
// resolved routing as the denominator of what was read. Complete is false
// whenever any named role could not be read; the omitted arm and its
// PalaceBootstrapRoleStatus notice explain why. There is no recall arm
// (ruling 25) and no mailbox arm in v1 (messaging is E03).
type PalaceBootstrapResponse struct {
	Profile string `json:"profile,omitempty"`
	// ProfileRevision identifies the native Palace profile catalog snapshot
	// used for this call. It is distinct from the configuration ledger revision.
	ProfileRevision uint64 `json:"profile_revision,omitempty"`
	// ConfigRevision is retained for wire compatibility with early scoped
	// bootstrap responses; new callers should use ProfileRevision.
	ConfigRevision  uint64                      `json:"config_revision,omitempty"`
	Scope           PalaceBootstrapScope        `json:"scope"`
	Roles           []PalaceBootstrapRoleStatus `json:"roles,omitempty"`
	Complete        bool                        `json:"complete"`
	Handoff         *PalaceBootstrapHandoff     `json:"handoff,omitempty"`
	PreviousHandoff *PalaceBootstrapStub        `json:"previous_handoff,omitempty"`
	Recent          []PalaceBootstrapStub       `json:"recent,omitempty"`
	Sessions        []PalaceBootstrapStub       `json:"sessions,omitempty"`
	Project         []PalaceBootstrapStub       `json:"project,omitempty"`
	Shared          []PalaceBootstrapStub       `json:"shared,omitempty"`
	About           []PalaceBootstrapStub       `json:"about,omitempty"`
}
