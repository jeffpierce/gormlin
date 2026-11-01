package seam

import (
	"context"
	"time"
)

// NativeContextCompactionObservation records a provider-confirmed native
// context compaction. Session contains the exact server thread and observed
// turn coordinates; ItemID identifies the completed contextCompaction item.
type NativeContextCompactionObservation struct {
	Session    ProviderSession `json:"session"`
	ItemID     string          `json:"item_id"`
	ObservedAt time.Time       `json:"observed_at"`
}

// NativeContextCompactionResult carries the authoritative remote qualification.
// Resume requires a confirmed Observation. A deliberate Import/Empty decision
// has no Observation: the old thread was not compacted and ordinary dispatch
// will initialize the chosen native context from retained host history.
type NativeContextCompactionResult struct {
	Decision    ContinuationDecision
	Observation *NativeContextCompactionObservation
}

const (
	NativeCompactionPending     = "pending"
	NativeCompactionInterrupted = "interrupted"
	NativeCompactionRefused     = "refused_no_effect"
	NativeCompactionConfirmed   = "confirmed"
)

// NativeContextCompactionIntent is immutable accepted-source evidence. Its
// outcome is stored separately so a crash after BeforeIssue remains pending.
type NativeContextCompactionIntent struct {
	Target               ContextCheckpointTarget `json:"target"`
	Decision             ContinuationDecision    `json:"decision"`
	ReservedCheckpointID OpaqueID                `json:"reserved_checkpoint_id"`
	CreatedAt            time.Time               `json:"created_at"`
}

// NativeContextCompactionRecord pairs immutable intent with its durable result.
type NativeContextCompactionRecord struct {
	Intent    NativeContextCompactionIntent `json:"intent"`
	State     string                        `json:"state"`
	Cause     *UnderlyingCause              `json:"cause,omitempty"`
	UpdatedAt time.Time                     `json:"updated_at"`
}

// NativeContextCompactionCallbacks keep provider transport code out of the
// host. Confirmed saves the checkpoint and resolves the intent atomically.
type NativeContextCompactionCallbacks struct {
	BeforeIssue func(context.Context, ContinuationDecision) error
	Refused     func(context.Context, UnderlyingCause) error
	Interrupted func(context.Context, UnderlyingCause) error
	Confirmed   func(context.Context, ContinuationDecision, NativeContextCompactionObservation) error
}

// NativeContextCompactor requests compaction on the accepted native session.
// It must not start a new model turn or attribute a second usage attempt.
type NativeContextCompactor interface {
	CompactContext(context.Context, DispatchRequest) (NativeContextCompactionResult, error)
}
