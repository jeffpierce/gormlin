package seam

// palace_maintenance.go — the canonical wire shapes for the audit query and the
// repair command of authority maintenance.
//
// Gormlin-native file; nothing ported.
// gormlin.palace.maintenance.audit.v1 is a QUERY; gormlin.palace.maintenance.repair.v1
// is a COMMAND. Nothing here is a View, a ViewSet or a Generation: the
// audit reports the Generation it read as a copy of that value's public fields.
//
// Every database is explicitly named and catalogued: no implicit default target, no
// wildcard, no catalog enumeration. Strict action-specific decoding, bounded
// payloads and rejected unknown/trailing fields are the transport edge's job
// (internal/bridge); this file names the shape only. Tool output is a bounded typed
// summary: never memory bodies, vectors or credential
// material — which is why the empty-subject finding carries a bounded rune-safe
// PREVIEW and never the content.

import "context"

// PalaceMaintenanceService is the audit read and the repair command on one
// service. Tool palace_maintenance's two actions drive exactly these two calls.
type PalaceMaintenanceService interface {
	AuditPalace(context.Context, PalaceMaintenanceAuditQuery) (PalaceMaintenanceAudit, error)
	RepairPalace(context.Context, PalaceMaintenanceRepairRequest) (PalaceMaintenanceRepairReceipt, error)
}

// Repair actions. repair_subjects fills an empty Subject with a deterministic
// mechanical fallback and never overwrites one. prune_edges is REPORT-ONLY in v1:
// an intra-database dangling row should not exist, and repairing one without
// knowing how it appeared masks a defect instead of curing it.
const (
	PalaceMaintenanceActionRepairSubjects = "repair_subjects"
	PalaceMaintenanceActionPruneEdges     = "prune_edges"
)

// Per-target dispositions. A preview returns would_repair, skipped with a reason,
// or not_found; a confirmed write additionally returns repaired, stale (the
// target's updated_at moved since the preview — a named skip inside an otherwise
// successful command, never a silent overwrite) and failed.
const (
	PalaceMaintenanceDispositionWouldRepair = "would_repair"
	PalaceMaintenanceDispositionRepaired    = "repaired"
	PalaceMaintenanceDispositionSkipped     = "skipped"
	PalaceMaintenanceDispositionNotFound    = "not_found"
	PalaceMaintenanceDispositionStale       = "stale"
	PalaceMaintenanceDispositionFailed      = "failed"
)

// Repair outcomes. applied is a repair_subjects fill that was persisted; report
// is prune_edges, which lists dangling rows and writes nothing.
const (
	PalaceMaintenanceOutcomeApplied = "applied"
	PalaceMaintenanceOutcomeReport  = "report"
)

// PalaceMaintenanceAuditFindingPageBound is the audit's page bound. Findings are
// pages ordered by id exposing total and offset, never silently truncated.
const PalaceMaintenanceAuditFindingPageBound = 100

// PalaceMaintenanceGeneration mirrors internal/palace.Generation's public fields
// only; it is a copy, never the internal type.
type PalaceMaintenanceGeneration struct {
	Sequence      uint64 `json:"sequence"`
	Digest        string `json:"digest"`
	GraphRevision uint64 `json:"graph_revision"`
}

// PalaceMaintenanceAuditQuery is the audit request: one explicitly named database
// plus one page offset shared by every finding list, bounded by
// PalaceMaintenanceAuditFindingPageBound.
type PalaceMaintenanceAuditQuery struct {
	Database    string `json:"database"`
	Offset      int    `json:"offset,omitempty"`
	Limit       int    `json:"limit,omitempty"`
	Freshness   string `json:"freshness,omitempty"`
	IncludeRows bool   `json:"include_rows,omitempty"`
}

// PalaceMaintenanceEmptySubject is one memory with no Subject: its id, a BOUNDED
// RUNE-SAFE preview of its content, and when it was created. The preview is the
// only content this surface ever carries.
type PalaceMaintenanceEmptySubject struct {
	MemoryID       int64  `json:"memory_id"`
	ContentPreview string `json:"content_preview"`
	CreatedAt      string `json:"created_at"`
}

// PalaceMaintenanceDanglingEdge is one intra-database edge row whose endpoint no
// longer resolves to a memory, with the missing side named.
type PalaceMaintenanceDanglingEdge struct {
	SourceID      int64  `json:"source_id"`
	TargetID      int64  `json:"target_id"`
	RelationType  string `json:"relation_type"`
	Class         int    `json:"class"`
	MissingSource bool   `json:"missing_source"`
	MissingTarget bool   `json:"missing_target"`
	Evidence      string `json:"evidence"`
}

// PalaceMaintenanceUnclassifiedRelation is one relation label the frozen relation
// table does not classify as active, with how many rows carry it and the
// classifier's machine-readable refusal reason. An unclassified label is an audit
// finding, never authority.
type PalaceMaintenanceUnclassifiedRelation struct {
	RelationType string `json:"relation_type"`
	Reason       string `json:"reason"`
	Rows         int    `json:"rows"`
	Example      string `json:"example,omitempty"`
}

// PalaceMaintenanceCohort mirrors internal/palace.VectorCohort's public fields.
type PalaceMaintenanceCohort struct {
	Model       string `json:"model"`
	InputScheme string `json:"input_scheme"`
	ModelDigest string `json:"model_digest"`
	Dimensions  int    `json:"dimensions"`
	Memories    int    `json:"memories"`
	Archived    int    `json:"archived"`
}

// PalaceMaintenanceAuthorityFindings is the authority half of the audit: the
// derived-exclusion count, the supersession fork heads as neutral ordered
// presentations, the duplicate-collapse outcome, the contradiction bundles and the
// write-fork conditions. Collapse is ok, fork or cycle; a fork or cycle is a
// graph-authoring problem reported here, never a retrieval failure.
type PalaceMaintenanceAuthorityFindings struct {
	Claims        int                      `json:"claims"`
	Excluded      int                      `json:"excluded"`
	Collapse      string                   `json:"collapse"`
	CollapseCause string                   `json:"collapse_cause,omitempty"`
	ForkHeadTotal int                      `json:"fork_head_total"`
	ForkHeads     []PalaceAuthorityReceipt `json:"fork_heads"`
	// Complete is explicit so older saved replies without it remain unknown.
	ForkHeadsComplete         bool                      `json:"fork_heads_complete"`
	ForkHeadCycles            int                       `json:"fork_head_cycles,omitempty"`
	ForkHeadSkippedSourceRows int                       `json:"fork_head_skipped_source_rows,omitempty"`
	ConflictTotal             int                       `json:"conflict_total"`
	Conflicts                 []PalaceAuthorityConflict `json:"conflicts"`
	WriteForkTotal            int                       `json:"write_fork_total"`
	WriteForks                []PalaceAuthorityReceipt  `json:"write_forks"`
}

// PalaceMaintenanceAudit is the audit reply for one named Generation. An EMPTY
// finding set is success and differs from an unavailable database: State names
// which it is, and nothing here ever concludes "no findings" from a snapshot that
// failed to load.
type PalaceMaintenanceAudit struct {
	Database   string                      `json:"database"`
	Generation PalaceMaintenanceGeneration `json:"generation"`
	State      string                      `json:"state"`
	BuiltAt    string                      `json:"built_at"`
	Offset     int                         `json:"offset"`
	Limit      int                         `json:"limit"`

	Memories     int `json:"memories"`
	Archived     int `json:"archived"`
	Foundational int `json:"foundational"`
	Edges        int `json:"edges"`

	EmptySubjectTotal int                             `json:"empty_subject_total"`
	EmptySubjects     []PalaceMaintenanceEmptySubject `json:"empty_subjects"`

	// MissingVector and Cohorts are read from the index-coverage projection
	// rather than counted again here,
	// so a superseded embedding profile is visible as its own cohort instead of as
	// absence, and audit cannot disagree with the index view about one snapshot.
	MissingVector       int                       `json:"missing_vector"`
	Embedded            int                       `json:"embedded"`
	Cohorts             []PalaceMaintenanceCohort `json:"cohorts"`
	CoverageUnavailable string                    `json:"coverage_unavailable,omitempty"`

	DanglingEdgeTotal int                             `json:"dangling_edge_total"`
	DanglingEdges     []PalaceMaintenanceDanglingEdge `json:"dangling_edges"`

	UnclassifiedRelationTotal int                                     `json:"unclassified_relation_total"`
	UnclassifiedRelations     []PalaceMaintenanceUnclassifiedRelation `json:"unclassified_relations"`
	UnclassifiedRows          int                                     `json:"unclassified_rows"`
	ClassifiedOnRead          int                                     `json:"classified_on_read"`

	Authority PalaceMaintenanceAuthorityFindings `json:"authority"`

	// SimilarityDuplicatesOwner names the boundary instead of reimplementing a
	// threshold scan: vector-similarity duplicate candidates belong to
	// the similarity projection.
	SimilarityDuplicatesOwner string `json:"similarity_duplicates_owner"`
}

// PalaceMaintenanceRepairRequest is the repair command. repair_subjects fills
// empty subjects (all of them, or only the listed ids) and persists the fill at
// once; the audit is the read-only look beforehand. prune_edges only reports.
type PalaceMaintenanceRepairRequest struct {
	Database string  `json:"database"`
	Action   string  `json:"action"`
	IDs      []int64 `json:"ids,omitempty"`
}

// PalaceMaintenanceRepairTarget is one target's disposition. ProposedSubject and
// ContentPreview appear on a plan and on a write; Reason names why a target was
// skipped. Nothing here carries a memory body.
type PalaceMaintenanceRepairTarget struct {
	MemoryID        int64  `json:"memory_id"`
	Disposition     string `json:"disposition"`
	Reason          string `json:"reason,omitempty"`
	ProposedSubject string `json:"proposed_subject,omitempty"`
	ContentPreview  string `json:"content_preview,omitempty"`
	ObservedUpdated string `json:"observed_updated_at,omitempty"`
}

// PalaceMaintenanceRepairReceipt is the repair reply: what was filled, what was
// skipped and why. It carries no memory body.
type PalaceMaintenanceRepairReceipt struct {
	Database string `json:"database"`
	Action   string `json:"action"`
	Outcome  string `json:"outcome"`

	Generation     PalaceMaintenanceGeneration  `json:"generation"`
	NextGeneration *PalaceMaintenanceGeneration `json:"next_generation,omitempty"`

	Planned  int `json:"planned"`
	Repaired int `json:"repaired"`
	Skipped  int `json:"skipped"`
	Stale    int `json:"stale"`

	Targets       []PalaceMaintenanceRepairTarget `json:"targets"`
	DanglingEdges []PalaceMaintenanceDanglingEdge `json:"dangling_edges,omitempty"`

	SavedAt string `json:"saved_at,omitempty"`

	// AddOnly states the standing restriction on the repair set: it writes only
	// absent data and never overwrites or deletes.
	AddOnly bool `json:"add_only"`
}
