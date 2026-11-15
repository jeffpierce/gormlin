package seam

import "context"

// These output defaults bound both content and metadata. Publication quota is
// charged durably before object creation, so orphaned objects cannot bypass it.
// Reaching a cap suppresses further retention, never pipe draining or control.
const (
	JobOutputChunkBytes   = 32 << 10
	JobOutputQueueBytes   = 256 << 10
	JobOutputPerJobBytes  = 8 << 20
	JobOutputTotalBytes   = 256 << 20
	JobOutputPerJobChunks = 4096
	JobOutputTotalChunks  = 65536
	JobOutputQueryBytes   = 64 << 10
	JobOutputQueryParts   = 128
)

// JobOutputCoverage describes the common stdout/stderr observed-byte address
// space. DurableThrough covers both saved bytes and explicitly retained gaps.
// ObservedThrough can be ahead only for a live capture; it is volatile evidence.
// A recovered incomplete capture exposes UnobservedTail, never guessed zero loss.
type JobOutputCoverage struct {
	JobTarget
	DurableThrough  int64    `json:"durable_through"`
	ObservedThrough *int64   `json:"observed_through,omitempty"`
	RetainedBytes   int64    `json:"retained_bytes"`
	DroppedBytes    int64    `json:"dropped_bytes"`
	ReservedBytes   int64    `json:"reserved_bytes"`
	ReservedChunks  int64    `json:"reserved_chunks"`
	Closed          bool     `json:"closed"`
	DrainComplete   bool     `json:"drain_complete"`
	UnobservedTail  bool     `json:"unobserved_tail"`
	LossReasons     []string `json:"loss_reasons"`
}

type JobOutputQuery struct {
	JobTarget
	Cursor   int64 `json:"cursor"` // Inclusive observed-byte offset, initially 0.
	MaxBytes int   `json:"max_bytes"`
}

// Data preserves raw bytes across arbitrary UTF-8 and stdout/stderr boundaries.
// JSON encodes []byte as base64. Renderers decode each source as streaming text,
// display gaps explicitly, and never execute markup or terminal escape codes.
// A missing/corrupt object is an error, not an empty successful segment.
type JobOutputPart struct {
	Start     int64           `json:"start"`
	End       int64           `json:"end"` // Exclusive; gaps can exceed MaxBytes.
	Source    JobOutputSource `json:"source,omitempty"`
	Data      []byte          `json:"data_base64,omitempty"`
	Gap       bool            `json:"gap"`
	GapReason string          `json:"gap_reason,omitempty"`
}

type JobOutputPage struct {
	Coverage        JobOutputCoverage `json:"coverage"`
	RequestedCursor int64             `json:"requested_cursor"`
	NextCursor      int64             `json:"next_cursor"`
	Parts           []JobOutputPart   `json:"parts"`
	HasMore         bool              `json:"has_more"`
	// Counts bytes replaced in this projection, not credentials or source loss.
	RedactedBytes int64 `json:"redacted_bytes,omitempty"`
	// Gaps or an open/unknown tail prevent complete source-context inspection.
	RedactionContextIncomplete bool `json:"redaction_context_incomplete,omitempty"`
}

// JobOutputCapture owns an independent bounded queue and persistence worker.
// Offer is safe concurrently; it copies at most queue capacity and never waits
// for DB/disk/pipe work. It assigns a single observed-byte sequence and records
// overflow as a gap, never blocks a process or job cancellation to save output.
type JobOutputCapture interface {
	Offer(JobOutputSource, []byte)
	// Finish closes input and flushes committed coverage. The first call starts
	// one finalization; retries wait for that same result. Context cancellation
	// only stops the caller waiting. drainComplete=false preserves unknown tail.
	// The process adapter must have stopped calling Offer before Finish.
	Finish(context.Context, bool) (JobOutputCoverage, error)
	Snapshot(context.Context) (JobOutputCoverage, error)
}

type JobOutputRepository interface {
	// Open verifies the exact durable job/owner and creates one capture before
	// launch. A previously opened capture is never reattached/replayed on boot.
	Open(context.Context, JobTarget, HostProcessIdentity) (JobOutputCapture, error)
	Read(context.Context, JobOutputQuery) (JobOutputPage, error)
	Inspect(context.Context, JobTarget) (JobOutputCoverage, error)
	// Abandon is used only after the authority has qualified dead ownership;
	// it closes coverage with unknown tail, without fabricating observed bytes.
	Abandon(context.Context, JobTarget) (JobOutputCoverage, error)
}
