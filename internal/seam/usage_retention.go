package seam

import "context"

// NativeUsageRetention separates the original durable attempt identity from
// the dispatch observer's live callbacks. Authority is shared by a message
// authority, not created per attempt; it must outlive its native processes.
type NativeUsageRetention struct {
	AttemptID OpaqueID
	Authority NativeUsageRetentionAuthority
}

type NativeUsageRetentionObserver interface {
	NativeUsageRetention() (NativeUsageRetention, error)
}

type NativeUsageRetentionAuthority interface {
	RetentionID() OpaqueID
	ObserveRetainedNativeUsage(context.Context, OpaqueID, UsageObservation) error
}
