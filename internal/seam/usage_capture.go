package seam

import (
	"context"
	"time"
)

// UsageSummaryCapture is a backend-only result. Summary contains the bounded
// wire page; Attempts holds the complete normalized window used to project its
// counters and groups. It must not be serialized into a usage query reply.
// All data is detached from the store and from later provider observations.
type UsageSummaryCapture struct {
	Summary  UsageSummaryReply  `json:"-"`
	Attempts []UsageAttemptView `json:"-"`
}

type UsageSummaryCapturer interface {
	CaptureSummary(context.Context, UsageSummaryRequest) (UsageSummaryCapture, error)
}

// UsageWindowAttemptReader is a legacy independent read, not a way to recover
// the evidence of an earlier summary. Use UsageSummaryCapturer for that join.
// A nonempty expected revision must be rejected rather than silently ignored.
type UsageWindowAttemptReader interface {
	AttemptsInWindow(context.Context, UsageFilter, time.Time, time.Time, string) ([]UsageAttemptView, error)
}
