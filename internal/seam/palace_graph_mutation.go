package seam

import "context"

type PalaceGraphMutationService interface {
	MutateGraph(context.Context, PalaceGraphMutation) (PalaceGraphReceipt, error)
}

type PalaceGraphMutation struct {
	CommandID     string            `json:"command_id"`
	Database      string            `json:"database"`
	Action        PalaceGraphAction `json:"action"`
	SourceID      int64             `json:"source_id"`
	TargetID      int64             `json:"target_id"`
	RelationType  string            `json:"relation_type"`
	Strength      *float64          `json:"strength,omitempty"`
	Bidirectional bool              `json:"bidirectional"`
}

type PalaceGraphReceipt struct {
	CommandID     string            `json:"command_id"`
	Database      string            `json:"database"`
	Action        PalaceGraphAction `json:"action"`
	SourceID      int64             `json:"source_id"`
	TargetID      int64             `json:"target_id"`
	RelationType  string            `json:"relation_type"`
	Bidirectional bool              `json:"bidirectional"`
	Added         int               `json:"added"`
	Removed       int               `json:"removed"`
	// AlreadyPresent is true when a link found every requested direction already
	// stored (same source, target, relation_type, semantic class): nothing was
	// written, added is 0 and graph_revision is unchanged.
	AlreadyPresent bool   `json:"already_present"`
	GraphRevision  uint64 `json:"graph_revision"`
	SavedAt        string `json:"saved_at"`
	// WrittenBy is who issued this command; a replay carries the ORIGINAL stamp.
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}
