package seam

// palace_crosslink.go — the canonical wire and port for the cross-database
// crosslink surface.
//
// Gormlin-native; nothing ported. Reference only: the earlier implementation's
// cross-database manager is the behavioral analogue; it has no command, revision fence
// or receipt, so nothing here is a port.
//
// This file carries the mutation half only; the query and follow
// wire shapes are palace_crosslink_query.go, split at a type boundary for the
// 300-line limit and governed by this header, and their Palace-side reader is
// internal/palace/crosslink_query.go under the same owner.
//
// Strict decoding (unknown and trailing fields rejected) is the bridge decoder's
// job at the boundary that reads these shapes; the types themselves state the
// exact field set it admits. ExpectedRevision is a required pointer so an
// omitted fence differs from revision 0.

import "context"

// PalaceCrosslinkMutationService is the one writer of crosslink bytes. The
// Store implements it; there is no alternate store writer.
type PalaceCrosslinkMutationService interface {
	MutateCrosslink(context.Context, PalaceCrosslinkMutation) (PalaceCrosslinkReceipt, error)
}

// PalaceCrosslinkMutation is gormlin.palace.crosslink.mutate.v1's request.
// Class is the stored EdgeClass number rather than a name, because the enum
// stays open at the storage boundary; this surface admits the semantic class
// only, and a citation-class cross row belongs to the citation reconciliation
// repair through the same store owner.
type PalaceCrosslinkMutation struct {
	CommandID     string   `json:"command_id"`
	Action        string   `json:"action"`
	SourceDB      string   `json:"source_db"`
	SourceID      int64    `json:"source_id"`
	TargetDB      string   `json:"target_db"`
	TargetID      int64    `json:"target_id"`
	RelationType  string   `json:"relation_type"`
	Class         int      `json:"class"`
	Strength      *float64 `json:"strength,omitempty"`
	Bidirectional bool     `json:"bidirectional"`
}

// PalaceCrosslinkReceipt is an effect receipt, not a current query: it reports
// what one command did and the revision it left behind.
//
// StoredStrength is present only when the type seam's lift clamped a stored
// strength above 1 to confidence 1 — and then
// carries the exact stored number, so the original value stays recoverable from
// the receipt without re-reading storage.
//
// AlreadyPresent is the third outcome beside a write and a replay: the exact
// tuple existed, nothing was applied, no revision advanced, and ExistingID and
// ExistingCreatedAt name the row that was already there. Bidirectional is
// creation metadata on the stored row and is never evidence that a reciprocal
// row exists now.
type PalaceCrosslinkReceipt struct {
	CommandID         string   `json:"command_id"`
	Action            string   `json:"action"`
	SourceDB          string   `json:"source_db"`
	SourceID          int64    `json:"source_id"`
	TargetDB          string   `json:"target_db"`
	TargetID          int64    `json:"target_id"`
	RelationType      string   `json:"relation_type"`
	Class             int      `json:"class"`
	Bidirectional     bool     `json:"bidirectional"`
	Added             int      `json:"added"`
	Removed           int      `json:"removed"`
	StoredStrength    *float64 `json:"stored_strength,omitempty"`
	CrosslinkRevision uint64   `json:"crosslink_revision"`
	SavedAt           string   `json:"saved_at"`
	AlreadyPresent    bool     `json:"already_present"`
	ExistingID        int64    `json:"existing_id,omitempty"`
	ExistingCreatedAt string   `json:"existing_created_at,omitempty"`
	// WrittenBy is who issued this command; a replay carries the ORIGINAL stamp.
	WrittenBy *WrittenBy `json:"written_by,omitempty"`
}
