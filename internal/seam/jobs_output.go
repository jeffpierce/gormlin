package seam

import "context"

// These output defaults bound one job's content and metadata. Reaching the
// per-job cap suppresses further retention for that job, never pipe draining
// or control. There is no cap across jobs: a shared total (256 MiB / 65536
// chunks) used to exist and, once old retained jobs had filled it, every new
// command lost all of its output (gormlin_bugs:387). What bounds retained
// output on disk is deleting or archiving jobs, not refusing new output.
//
// JobOutputPerJobBytes is a runaway guard, not a budget: a command that prints
// without end stops being retained there. It was 8 MiB with a separate count
// of 4096 chunks, and a build that printed a line every few milliseconds
// reached the count in under a minute with a few hundred KiB kept (ruling
// gormlin:274). There is no chunk count now. Each retained chunk is charged
// JobOutputChunkOverheadBytes on top of its data instead, so a job that writes
// one byte at a time still cannot grow its log without bound.
const (
	JobOutputChunkBytes         = 32 << 10
	JobOutputQueueBytes         = 256 << 10
	JobOutputPerJobBytes        = 64 << 10 // SCRATCH PROBE 805 ONLY: never merge
	JobOutputChunkOverheadBytes = 64
	JobOutputQueryBytes         = 64 << 10
	JobOutputQueryParts         = 128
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
	// DecodeWindowsText requests the model-facing projection, not a change
	// to retained output. The job authority qualifies the exact producer.
	DecodeWindowsText bool `json:"-"`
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
	// WindowsTextProjected means Data is display bytes but Start/End index
	// source bytes. This never travels on the raw job output bridge.
	WindowsTextProjected bool `json:"-"`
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
