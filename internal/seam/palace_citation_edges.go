// Gormlin-native. Wire shapes for stored citation edges: the outcome a memory
// write reports for the citation-class "references" edges it maintains, and
// the palace_citations repair command that backfills them for memories written
// before the write path maintained them.
package seam

import "context"

// Citation edge write outcomes. applied: every planned edge change landed.
// unchanged: nothing to change. pending: at least one change could not land
// yet (Cause names why) and the store retries it until it does.
const (
	PalaceCitationEdgesApplied   = "applied"
	PalaceCitationEdgesUnchanged = "unchanged"
	PalaceCitationEdgesPending   = "pending"
)

// PalaceCitationEdgeOutcome counts one memory write's citation edge changes.
// Dangling refs name a missing memory; OutOfScope refs name a catalogued
// database that could not be read during the write. Neither makes an edge.
type PalaceCitationEdgeOutcome struct {
	Added      int    `json:"added"`
	Removed    int    `json:"removed"`
	Dangling   int    `json:"dangling"`
	OutOfScope int    `json:"out_of_scope"`
	Outcome    string `json:"outcome"`
	Cause      string `json:"cause,omitempty"`
}

// PalaceCitationsRepairRequest backfills citation edges for every memory in
// Databases. DryRun (the default) only counts; applying needs DryRun false
// and Confirm true.
type PalaceCitationsRepairRequest struct {
	Databases []string `json:"databases"`
	DryRun    bool     `json:"dry_run"`
	Confirm   bool     `json:"confirm"`
}

// PalaceCitationsRepairDatabase is one source database's part of a repair.
type PalaceCitationsRepairDatabase struct {
	Database    string `json:"database"`
	Sources     int    `json:"sources"`
	Created     int    `json:"created"`
	Removed     int    `json:"removed"`
	Dangling    int    `json:"dangling"`
	OutOfScope  int    `json:"out_of_scope"`
	Unavailable bool   `json:"unavailable,omitempty"`
}

// PalaceCitationsRepairReceipt reports what a repair found (dry run) or did.
type PalaceCitationsRepairReceipt struct {
	Applied   bool                            `json:"applied"`
	DryRun    bool                            `json:"dry_run"`
	Created   int                             `json:"created"`
	Removed   int                             `json:"removed"`
	Dangling  int                             `json:"dangling"`
	Databases []PalaceCitationsRepairDatabase `json:"databases"`
}

// PalaceCitationsRepairService is the repair command's owner, the Palace store.
type PalaceCitationsRepairService interface {
	RepairCitations(context.Context, PalaceCitationsRepairRequest) (PalaceCitationsRepairReceipt, error)
}
