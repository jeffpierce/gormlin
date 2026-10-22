// Package palace owns the private local memory store. It intentionally does
// not import the operational ledger or expose its snapshot types elsewhere.
package palace

import (
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// EmbeddingConfig is the runtime profile read from the single config
// authority. The clean-room store records it for future embedding work; it
// never turns a settings save into a network call or a vector rewrite.
type EmbeddingConfig struct {
	Revision                    uint64
	OllamaURL, Model, KeepAlive string
	TimeoutSeconds              int
}

// Memory matches the durable Palace memory record, including fields needed to
// read existing quarry gob snapshots without dropping their metadata.
type Memory struct {
	ID                                              int64
	CreatedAt, UpdatedAt                            time.Time
	InstanceID                                      string
	Project                                         []string
	MemoryType, Subject, Content                    string
	Keywords, Tags                                  []string
	Foundational, IsArchived                        bool
	AccessCount                                     int64
	LastAccessed                                    time.Time
	Vector                                          []float32
	SourceType, SourceContext, SourceSessionID      string
	ExpiresAt                                       *time.Time
	Private                                         bool
	AllowedInstances                                []string
	EmbedModel, EmbedModelVersion, EmbedModelDigest string
	// CreatedBy and UpdatedBy record who wrote the record
	// (docs/contracts/palace-face-access.md section 1). nil is a legacy row,
	// read as "writer not recorded" and never backfilled. Create sets both; an
	// edit sets UpdatedBy and keeps CreatedBy. Embedding and index workers never
	// touch either. Additive gob fields: an older snapshot decodes them as nil.
	CreatedBy, UpdatedBy *seam.WriterStamp
}

// EdgeClass is the storage semantics of one graph row. The constants are
// declared here once and imported by every graph, citation, similarity and
// authority leaf — ruling 35 — so no file carries an EdgeClass literal again.
//
// The numbers match the quarry's table exactly (semantic 1 through suggestion
// 4), which is what lets a quarry .bin/.gob row be classified on read instead
// of migrated — ruling 13. The zero value is the unclassified legacy row the
// graph query already names: it is never a writable claim and never a new
// class. Only EdgeClassSemantic carries an authored claim; citation and
// similarity rows are rebuildable derived state.
type EdgeClass int

const (
	EdgeClassUnclassified EdgeClass = 0
	EdgeClassSemantic     EdgeClass = 1
	EdgeClassCitation     EdgeClass = 2
	EdgeClassSimilarity   EdgeClass = 3
	EdgeClassSuggestion   EdgeClass = 4
)

// RelationType names one stored relation. Edge.RelationType stays a plain
// string, so the alias documents the vocabulary without changing a single
// durable byte or gob field type.
//
// This is the frozen v1 table's vocabulary and nothing more — rulings 20 and
// 35. The policy rows that go with these names (direction, inverse, symmetry,
// classification, active-versus-gated status) are crosslink's read-only frozen
// copy — ruling 40 — and a byte-owning registry is a later amendment. The
// first four are the core types indexing and ranking already read; the rest are
// registered so a caller naming one gets a gated answer, not an unknown one.
type RelationType = string

const (
	RelationRelatesTo   RelationType = "relates_to"
	RelationSupersedes  RelationType = "supersedes"
	RelationDerivedFrom RelationType = "derived_from"
	RelationReferences  RelationType = "references"
	RelationAmends      RelationType = "amends"
	RelationContradicts RelationType = "contradicts"
	RelationDuplicateOf RelationType = "duplicate_of"
	RelationImplements  RelationType = "implements"
	RelationDependsOn   RelationType = "depends_on"
	RelationResolves    RelationType = "resolves"
	RelationCausedBy    RelationType = "caused_by"
	RelationPartOf      RelationType = "part_of"
)

// EdgeDirection is the traversal direction of one graph row, always relative
// to the node being expanded or queried. Declared here once beside EdgeClass
// and RelationType, by the Store owner, for the same reason ruling 35 gives
// for those two: it is shared graph vocabulary that the crosslink owner's walk
// and expansion policy and the authority owner's path receipts all read, and a
// second copy in any of them would be a second vocabulary.
//
// PORT NOTE / needs a manifest row: the quarry declares this type in
// internal/palace/graph_semantic_read.go, which
// contracts/catalog/palace-port-manifest.v1.md lists under "not ported in v1"
// (graph read and traversal is already owned by palace-graph-query.v1.md, whose
// W file is graph_query.go). The manifest therefore has no row that lands
// EdgeDirection anywhere, while three ported crosslink/authority files require
// it. The two values are byte-identical to the strings graph_query.go already
// validates on the wire ("outgoing", "incoming"; graph_query.go's third wire
// value "both" is a query fan-out option, not a row direction, and stays a
// plain string there), so this is one vocabulary, not two. Placement follows
// R35's pattern rather than a ruling — confirm or reassign it.
type EdgeDirection string

const (
	EdgeDirectionOutgoing EdgeDirection = "outgoing"
	EdgeDirectionIncoming EdgeDirection = "incoming"
)

type Edge struct {
	SourceID, TargetID int64
	RelationType       string
	Class              EdgeClass
	Strength           float64
	CreatedAt          time.Time
	CreatedBy          string
	Bidirectional      bool
	Metadata           map[string]interface{}
	// AuthoredBy records who wrote this row (docs/contracts/palace-face-access.md
	// section 1). CreatedBy above is the legacy classification tag ('auto',
	// 'auto-ref', 'palace.graph.mutate') and is never reused for a writer.
	AuthoredBy *seam.WriterStamp
}

type DatabaseMeta struct {
	Name, Description string
	CreatedAt         time.Time
}

type snapshotData struct {
	Name                 string
	PersistenceLineageID string
	AppliedWALSequence   uint64
	Memories             map[int64]*Memory
	NextID               int64
	GraphRevision        uint64
	OutEdges             map[int64][]*Edge
	InEdges              map[int64][]*Edge
	BrowserImports       map[string]browserAnswerImport
	InstructionSnapshots map[string]instructionSnapshot
	MemoryReceipts       map[string]memoryMutationReceipt
	EmbeddingReceipts    map[string]semanticEmbeddingReceipt
	AutoEmbeds           map[int64]autoEmbedJob
	IndexRuns            map[string]indexRun
	IndexReceipts        map[string]indexCommandReceipt
	GraphReceipts        map[string]graphMutationReceipt
	// MaintenanceReceipts is the family the Store owns for the maintenance and
	// audit commands — ruling 42 — keyed by command id and preserved by every
	// clone and compatibility path, like the four receipt maps beside it. It is
	// bounded by contracts/catalog/command-receipt-retention.v1.md. A snapshot
	// written before the field existed decodes with none, and none is never
	// backfilled into it.
	MaintenanceReceipts map[string]maintenanceReceipt
}

type graphMutationReceipt struct {
	CommandID, RequestDigest, Database, Action, RelationType string
	SourceID, TargetID, Added, Removed                       int64
	Bidirectional                                            bool
	GraphRevision                                            uint64
	SavedAt                                                  string
	// Writer is the receipt's key principal and its replayed provenance. nil
	// marks a receipt stored before writer tracking (bare command_id key).
	Writer *seam.WriterStamp
}

// browserAnswerImport is Palace-private provenance. Its exported fields are
// intentional: encoding/gob ignores unexported fields even in a private type.
type browserAnswerImport struct {
	PrincipalID, ConversationID, OperationID, MessageID string
	SourceKey, PayloadDigest, ObservedURL               string
	MemoryID                                            int64
	ReceiptID, SavedAt, VerifiedAt                      string
}

// instructionSnapshot is Palace-private immutable content selected by an
// operator. The map key and Digest are the same content address; the digest
// itself is excluded from the hash input.
type instructionSnapshot struct {
	Database, SourceUpdatedAt, Subject, Content string
	MemoryID                                    int64
	Digest                                      string
}

// memoryMutationReceipt is Palace-native idempotency state. It intentionally
// stores the resulting private record so a replay remains exact after reopen.
type memoryMutationReceipt struct {
	CommandID, RequestDigest, Database, Action, SavedAt string
	Memory                                              Memory
	// Writer is the stamp of the command (the saver or the deleter). nil marks
	// a receipt stored before writer tracking.
	Writer *seam.WriterStamp
}

type catalogSnapshot struct {
	Databases       map[string]*DatabaseMeta
	DefaultDatabase string
	// PalaceProfiles is the Palace-native routing registry. These additive gob
	// fields preserve older catalogs; initialization is separate from an empty
	// profile list so startup can migrate an existing config projection once.
	PalaceProfilesInitialized bool
	PalaceProfileRevision     uint64
	PalaceProfiles            []seam.PalaceProfile
	// Additive command receipts for explicit catalog creation. There can be at
	// most one successful creation receipt per catalogued database name.
	DatabaseCreateReceipts map[string]databaseCreateReceipt
	// The four fields below are the crosslink surface's durable bytes, additive
	// on W's own catalog file `_gormlin-meta.gob` — the one file the backup set
	// already names — rather than a new file (rulings 21, 43). Gob leaves an
	// older file's absent fields at zero and crosslink_store.go normalizes that
	// to empty state at revision 0; nothing is ever backfilled. The crosslink
	// revision lives here and never on a database's Generation (ruling 6), and
	// the quarry's `_meta.gob` is never written.
	//
	// CrossReceipts is the fifth thing the "Crosslink state" section's three
	// named fields imply rather than list: the command receipts that make a
	// replay exact after reopen must be flushed in the same transaction as the
	// rows and the revision, and a crosslink write may not touch a per-database
	// snapshot, so they are additive on this file too. The family is bounded by
	// contracts/catalog/command-receipt-retention.v1.md.
	CrossEdges        []*CrossDBEdge
	NextCrossID       int64
	CrosslinkRevision uint64
	CrossReceipts     map[string]crosslinkMutationReceipt
}
