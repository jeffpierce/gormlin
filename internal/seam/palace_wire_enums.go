package seam

// Closed string sets that cross the Palace wire. The generated TypeScript
// layer emits each as a literal union, so these constants are the single
// authoritative vocabulary for the page.

// PalaceArchive selects which archive state a Palace query or index run covers.
type PalaceArchive string

const (
	PalaceArchiveActive   PalaceArchive = "active"
	PalaceArchiveArchived PalaceArchive = "archived"
	PalaceArchiveAll      PalaceArchive = "all"
)

// PalaceMemoryAction is the verb of a memory mutation command.
type PalaceMemoryAction string

const (
	PalaceMemorySave        PalaceMemoryAction = "save"
	PalaceMemoryDelete      PalaceMemoryAction = "delete"
	PalaceMemoryEditAction  PalaceMemoryAction = "edit"
	PalaceMemoryCopyForward PalaceMemoryAction = "copy_forward"
)

// PalaceEmbeddingState is the auto-embedding state a memory receipt reports.
type PalaceEmbeddingState string

const (
	PalaceEmbeddingNotApplicable PalaceEmbeddingState = "not_applicable"
	PalaceEmbeddingNotQueued     PalaceEmbeddingState = "not_queued"
	PalaceEmbeddingSuperseded    PalaceEmbeddingState = "superseded"
	PalaceEmbeddingQueued        PalaceEmbeddingState = "queued"
	PalaceEmbeddingIndexed       PalaceEmbeddingState = "indexed"
	PalaceEmbeddingFailed        PalaceEmbeddingState = "failed"
)

// PalaceGraphDirection is which edges of a memory a graph query returns.
type PalaceGraphDirection string

const (
	PalaceGraphOutgoing PalaceGraphDirection = "outgoing"
	PalaceGraphIncoming PalaceGraphDirection = "incoming"
	PalaceGraphBoth     PalaceGraphDirection = "both"
)

// PalaceGraphAction is the verb of a relationship mutation.
type PalaceGraphAction string

const (
	PalaceGraphLink   PalaceGraphAction = "link"
	PalaceGraphUnlink PalaceGraphAction = "unlink"
)

// PalaceIndexMode selects which memories an index run covers.
type PalaceIndexMode string

const (
	PalaceIndexModeMissing PalaceIndexMode = "missing"
	PalaceIndexModeRepair  PalaceIndexMode = "repair"
	PalaceIndexModeAll     PalaceIndexMode = "all"
)

// PalaceIndexState is the lifecycle state of an index run.
type PalaceIndexState string

const (
	PalaceIndexQueued          PalaceIndexState = "queued"
	PalaceIndexRunning         PalaceIndexState = "running"
	PalaceIndexStopping        PalaceIndexState = "stopping"
	PalaceIndexStopped         PalaceIndexState = "stopped"
	PalaceIndexInterrupted     PalaceIndexState = "interrupted"
	PalaceIndexCompleted       PalaceIndexState = "completed"
	PalaceIndexCompletedErrors PalaceIndexState = "completed_errors"
)

// PalaceIndexAction is the verb of an index run control command.
type PalaceIndexAction string

const (
	PalaceIndexStop   PalaceIndexAction = "stop"
	PalaceIndexResume PalaceIndexAction = "resume"
)

// PalaceRecallGate is the relevance-gate decision on a recall page or item.
// The constants live in palace_recall_arms.go. Empty means no decision, which
// the generated type admits as the empty-string member.
type PalaceRecallGate string

// PalaceRecallGateNone is the empty decision.
const PalaceRecallGateNone PalaceRecallGate = ""
