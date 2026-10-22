package palace

// crosslink_types.go — the durable cross-database edge row, its identity tuple
// and its command receipt (contracts/catalog/palace-port-manifest.v1.md row
// 297, owns_bytes yes).
//
// W-native; no quarry provenance. Reference only:
// internal/palace/types.go (CrossDBEdge) @ db473fe6225d9a91db429be4e9971df576db17d7
// for the stored field set, and internal/palace/dbmanager_cross_class.go @ the
// same commit for class-in-identity. The quarry has no command id, no revision
// and no receipt on this surface, so this file is not a port of either.
//
// contracts/catalog/palace-crosslink.v1.md "Crosslink state" is the authority
// for identity: source database, source ID, target database, target ID,
// relation type and class together. The assigned ID is a monotonic provenance
// handle, never the dedup key, which is why crosslinkIdentity has no ID field.
// Citation-class and authored rows between one pair are distinct facts.
//
// R22 undecided nothing here: the exact stored strength travels on the receipt
// (see crosslinkMutationReceipt.StoredStrength) and the stored row keeps the
// number it was written with; no byte is ever rewritten to fit a range.

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

const (
	// crosslinkCapacityBound is the write refusal in
	// palace-crosslink.v1.md "Failure, bounds, diagnostics": a link that would
	// take the population past it refuses ERR-COMMIT-CONFLICT with cause
	// crosslink_bound_exceeded rather than trimming or half-applying.
	crosslinkCapacityBound = 100_000
	// crosslinkCommandIDLimit matches graphCommandIDLimit: one command-id
	// vocabulary across the Palace command families.
	crosslinkCommandIDLimit = 128
	// crosslinkReceiptFamily names this receipt family for
	// contracts/catalog/command-receipt-retention.v1.md, which bounds every
	// family independently. The rows live in the catalog file rather than a
	// per-database snapshot because no crosslink write may touch a
	// per-database snapshot or move a database Generation digest.
	crosslinkReceiptFamily = "crosslink_mutate"
	// crosslinkReceiptBound and crosslinkReceiptFloor are that contract's
	// bound and floor, unchanged: at most 256 receipts per family, and a
	// receipt younger than 24 hours is never evicted whatever the bound says.
	crosslinkReceiptBound = 256
	crosslinkReceiptFloor = 24 * time.Hour
)

// CrossDBEdge is one durable cross-database edge row. Field names and gob
// ordering match the quarry's row so a legacy `_meta.gob` adopts without a
// migration file; Class is the open EdgeClass from types.go (ruling 35), so a
// zero or unknown stored class stays visible with its value.
//
// ID is assigned by the store from NextCrossID and is provenance only: two rows
// with the same identity tuple are the same fact whatever their IDs, and no
// caller may address a row by ID.
type CrossDBEdge struct {
	ID            int64
	SourceDB      string
	SourceID      int64
	TargetDB      string
	TargetID      int64
	RelationType  string
	Class         EdgeClass
	Strength      float64
	CreatedAt     time.Time
	CreatedBy     string
	Bidirectional bool
	Metadata      map[string]interface{}
	// AuthoredBy records who wrote this row. CreatedBy above is the legacy
	// classification tag and is never reused for a writer. nil is a legacy row.
	AuthoredBy *seam.WriterStamp
}

// crosslinkIdentity is the dedup key: the six fields the contract names, and
// nothing else. Strength, bidirectional, creation time and the assigned ID are
// all row attributes, not identity.
type crosslinkIdentity struct {
	sourceDB     string
	sourceID     int64
	targetDB     string
	targetID     int64
	relationType string
	class        EdgeClass
}

// identity reads one row's dedup key. A nil row has no identity and never
// matches one, so a nil slot can neither dedup a link nor satisfy an unlink.
func (e *CrossDBEdge) identity() (crosslinkIdentity, bool) {
	if e == nil {
		return crosslinkIdentity{}, false
	}
	return crosslinkIdentity{sourceDB: e.SourceDB, sourceID: e.SourceID, targetDB: e.TargetDB,
		targetID: e.TargetID, relationType: e.RelationType, class: e.Class}, true
}

// clone detaches one row, including its metadata map, so a cloned state shares
// nothing writable with the state it was cloned from.
func (e *CrossDBEdge) clone() *CrossDBEdge {
	if e == nil {
		return nil
	}
	out := *e
	if e.Metadata != nil {
		out.Metadata = make(map[string]interface{}, len(e.Metadata))
		for key, value := range e.Metadata {
			out.Metadata[key] = value
		}
	}
	return &out
}

// crosslinkMutationReceipt is the durable effect receipt for one crosslink
// command, keyed by command id inside the catalog file. RequestDigest is the
// exact normalized request, so a replay of the same payload returns this
// receipt and a conflicting payload at the same key refuses.
//
// StoredStrength and StrengthClamped carry ruling 22: when the written strength
// exceeds 1 the hop reads confidence 1 and this receipt keeps the exact stored
// number. ExistingID and ExistingCreatedAt are set only for the already-present
// outcome, which applies nothing and advances no revision.
type crosslinkMutationReceipt struct {
	CommandID, RequestDigest, Family string
	Action                           string
	SourceDB                         string
	SourceID                         int64
	TargetDB                         string
	TargetID                         int64
	RelationType                     string
	Class                            EdgeClass
	Bidirectional                    bool
	Added, Removed                   int64
	StoredStrength                   float64
	StrengthClamped                  bool
	CrosslinkRevision                uint64
	SavedAt, ExistingCreatedAt       string
	ExistingID                       int64
	AlreadyPresent                   bool
	// Writer is the receipt's key principal and replayed provenance. nil marks
	// a receipt stored before writer tracking (bare command_id key).
	Writer *seam.WriterStamp
}

func crosslinkReceiptWriter(r crosslinkMutationReceipt) *seam.WriterStamp { return r.Writer }

// crosslinkReceiptKey is the key a stored receipt lives under: composite for a
// writer-tracked receipt, the bare command id for a legacy one.
func crosslinkReceiptKey(r crosslinkMutationReceipt) string {
	return receiptKeyFor(r.Writer, r.CommandID)
}

// databasePair is the receipt's routing identity for the replay check: a
// command id is only a replay of the same command when the database pair and
// action match too.
func (r crosslinkMutationReceipt) databasePair() (string, string) { return r.SourceDB, r.TargetDB }

// crosslinkReceiptWire renders a durable receipt onto the wire. replayed is the
// caller's fact, not the receipt's: the same stored row answers a first reply
// and a retry, and only the caller knows which one this is.
func (s *Store) crosslinkReceiptWire(in crosslinkMutationReceipt, replayed bool) seam.PalaceCrosslinkReceipt {
	out := seam.PalaceCrosslinkReceipt{
		CommandID: in.CommandID, Action: in.Action,
		SourceDB: in.SourceDB, SourceID: in.SourceID,
		TargetDB: in.TargetDB, TargetID: in.TargetID,
		RelationType: in.RelationType, Class: int(in.Class), Bidirectional: in.Bidirectional,
		Added: int(in.Added), Removed: int(in.Removed),
		CrosslinkRevision: in.CrosslinkRevision, SavedAt: in.SavedAt,
		Replayed: replayed, AlreadyPresent: in.AlreadyPresent,
		ExistingID: in.ExistingID, ExistingCreatedAt: in.ExistingCreatedAt,
		WrittenBy: s.writtenBy(in.Writer),
	}
	if in.StrengthClamped {
		stored := in.StoredStrength
		out.StoredStrength = &stored
	}
	return out
}
