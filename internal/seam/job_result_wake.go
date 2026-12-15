package seam

import (
	"context"
	"time"
)

const JobTerminalResultSchema = "gormlin.job.terminal-result.v1"

type JobResultDeliveryState string

const (
	JobResultPending   JobResultDeliveryState = "pending"
	JobResultHeld      JobResultDeliveryState = "held"
	JobResultEnrolled  JobResultDeliveryState = "wake_enrolled"
	JobResultDelivered JobResultDeliveryState = "delivered"
	JobResultDismissed JobResultDeliveryState = "dismissed"
)

// JobTerminalResult is bounded structured evidence. Output is inspectable by
// exact JobTarget through the existing output authority, not copied into this
// outbox or promoted into instructions. SourceReceiptID is the real job receipt.
type JobTerminalResult struct {
	SchemaVersion   string          `json:"schema_version"`
	Source          JobTarget       `json:"source"`
	SourceReceiptID OpaqueID        `json:"source_receipt_id"`
	WaiterID        OpaqueID        `json:"waiter_id"`
	Parent          JobParent       `json:"parent"`
	Outcome         JobOutcome      `json:"outcome"`
	ReasonCode      string          `json:"reason_code"`
	Exit            *JobProcessExit `json:"exit,omitempty"`
	ObservedAt      time.Time       `json:"observed_at"`
}
type JobResultOutboxRecord struct {
	// The job allocates the queue item with its result. Older rows recover it from the original wake.
	InboxItemID OpaqueID               `json:"inbox_item_id,omitempty"`
	ResultID    OpaqueID               `json:"result_id"`
	Revision    int64                  `json:"revision"`
	Result      JobTerminalResult      `json:"result"`
	State       JobResultDeliveryState `json:"state"`
	ReasonCode  string                 `json:"reason_code,omitempty"`
	Publication *JobResultPublication  `json:"publication,omitempty"`
	Resolution  *JobResultResolution   `json:"resolution,omitempty"`
	CreatedAt   time.Time              `json:"created_at"`
	UpdatedAt   time.Time              `json:"updated_at"`
}
type JobResultPublication struct {
	ResultID  OpaqueID      `json:"result_id"`
	ReceiptID OpaqueID      `json:"receipt_id"`
	Wake      WakeAdmission `json:"wake"`
	CreatedAt time.Time     `json:"created_at"`
}
type JobResultDelivery struct {
	State       JobResultDeliveryState `json:"state"`
	ReasonCode  string                 `json:"reason_code,omitempty"`
	Publication *JobResultPublication  `json:"publication,omitempty"`
}

// PublishJobResult saves the inbox item, records its enrollment in the job,
// then makes the item runnable. On interrupted enrollment the queue carries
// the same publication through the next restore.
type JobResultPublisher interface {
	// currentConfigRevision is the revision that authorizes this newly-created
	// wake. The result/source keeps its original accepted revision separately.
	PublishJobResult(context.Context, OpaqueID, uint64) (JobResultPublication, error)
}

// JobResultRetentionError means the inbox accepted the result but saving
// enrollment failed. Keep the same item for retry instead of recording a hold.
type JobResultRetentionError struct{ Err error }

func (e *JobResultRetentionError) Error() string { return e.Err.Error() }
func (e *JobResultRetentionError) Unwrap() error { return e.Err }

// Pending and previously published results can also be settled directly.
// The historical wake_enrolled wire label denotes that retained publication,
// never a separate model dispatch. Shared batch acceptance/result is delivery.
type JobResultOutbox interface {
	PendingJobResults(context.Context, int) ([]JobResultOutboxRecord, error)
	RecordJobResultDelivery(ctx context.Context, resultID OpaqueID, expectedRevision int64, delivery JobResultDelivery) (JobResultOutboxRecord, error)
}
