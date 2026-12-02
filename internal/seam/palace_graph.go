package seam

import "context"

// PalaceGraphService projects explicit native relationships without exporting
// memory bodies or treating graph data as elected agent instructions.
type PalaceGraphService interface {
	QueryGraph(context.Context, PalaceGraphQuery) (PalaceGraphPage, error)
}

type PalaceGraphQuery struct {
	Database  string               `json:"database"`
	MemoryID  int64                `json:"memory_id"`
	Direction PalaceGraphDirection `json:"direction"`
	Offset    int                  `json:"offset"`
	Limit     int                  `json:"limit"`
	// Intent is "current" (the default) or "historical": under current a row
	// whose other end is archived is not listed (Jeff 2026-12-01 14:00 PT).
	Intent string `json:"intent,omitempty"`
}

type PalaceGraphMemory struct {
	ID        int64  `json:"id"`
	Subject   string `json:"subject"`
	UpdatedAt string `json:"updated_at"`
	Archived  bool   `json:"archived"`
	Missing   bool   `json:"missing"`
	// WrittenBy is the memory's last writer. Absent for a missing endpoint.
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}

type PalaceGraphEdge struct {
	Source        PalaceGraphMemory `json:"source"`
	Target        PalaceGraphMemory `json:"target"`
	RelationType  string            `json:"relation_type"`
	Class         string            `json:"class"`
	ClassValue    int               `json:"class_value"`
	Strength      float64           `json:"strength"`
	CreatedAt     string            `json:"created_at"`
	Bidirectional bool              `json:"bidirectional"`
	// AuthoredBy is who authored this relationship row. It is distinct from
	// the legacy classification creator tag, which is never exposed as a writer.
	AuthoredBy *WrittenBy `json:"authored_by,omitempty"`
	// Derived is true for a projection-derived edge that is not stored.
	Derived bool `json:"derived,omitempty"`
}

type PalaceGraphPage struct {
	Database      string               `json:"database"`
	Memory        PalaceGraphMemory    `json:"memory"`
	GraphRevision uint64               `json:"graph_revision"`
	Direction     PalaceGraphDirection `json:"direction"`
	Edges         []PalaceGraphEdge    `json:"edges"`
	Total         int                  `json:"total"`
	Offset        int                  `json:"offset"`
	Limit         int                  `json:"limit"`
	ObservedAt    string               `json:"observed_at"`
	// DerivedEdges are the similarity projection's neighbors of this memory in
	// the requested direction (relation "similar", class "similarity",
	// strength = cosine), clearly apart from the stored, paged Edges. They are
	// not stored and not paged. DerivedState is "ready" or why they are absent.
	DerivedEdges []PalaceGraphEdge `json:"derived_edges"`
	DerivedState string            `json:"derived_state"`
	// SimilarityBuild is the typed degraded state while the similarity
	// projection is built off the caller's path (DerivedState
	// "similarity_building"): cause, phase, progress, operation id. With phase
	// "failed" it is the last failed build, whose retry is not due; DerivedState
	// is then that failure's typed cause.
	SimilarityBuild *PalaceSimilarityDegradation `json:"similarity_build,omitempty"`
	// Intent is the intent the page was read under; under current, rows whose
	// other end is archived are left out of Edges and Total and counted in
	// SkippedArchived.
	Intent          string `json:"intent"`
	SkippedArchived int    `json:"skipped_archived,omitempty"`
}
