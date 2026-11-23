package seam

import "time"

// A goal turn that failed because the model provider was briefly unavailable
// (overloaded, rate limited, a server error: the provider's own typed
// "safe to retry after backoff") does not count toward repeated_primary_failure.
// The goal stays active and the host tries again after a growing wait, for at
// most GoalProviderWaitCap of consecutive failures; then it blocks with
// GoalBlockerProviderUnavailable.
const (
	// GoalBoundaryAwaitProvider is the decision outcome of such a failed turn.
	GoalBoundaryAwaitProvider = "await_provider"
	// GoalBoundaryReasonProviderWait is the reason on that decision;
	// GoalBoundaryReasonProviderRetry the reason on the continuation the host
	// starts when the wait is over.
	GoalBoundaryReasonProviderWait  = "transient_provider_failure"
	GoalBoundaryReasonProviderRetry = "provider_retry"
	// GoalBlockerProviderUnavailable is the blocker kind after the cap.
	GoalBlockerProviderUnavailable = "provider_unavailable"
	GoalProviderWaitCap            = 2 * time.Hour
)
