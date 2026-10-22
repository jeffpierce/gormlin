package message

// Operator-facing wording for provider retry cards and outcomes.

import (
	"fmt"
	"math"
	"strings"
	"time"

	"github.com/jeffpierce/gormlin/internal/provider"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func retryProgressText(failure provider.HTTPRetryFailure, delay time.Duration, nextAttempt int) string {
	return fmt.Sprintf("%s; retrying in %s (attempt %d of %d)", retryFailureName(failure), retryDuration(delay), nextAttempt, providerHTTPRetryLimit+1)
}

func retryFailureName(failure provider.HTTPRetryFailure) string {
	if failure.Status > 0 {
		return fmt.Sprintf("%s returned %d (%s)", failure.Provider, failure.Status, strings.ReplaceAll(failure.Cause, "_", " "))
	}
	cause := strings.ReplaceAll(failure.Cause, "_", " ")
	switch failure.Cause {
	case "connection_timeout", "connection_reset":
		return fmt.Sprintf("%s %s", failure.Provider, cause)
	case "":
		return fmt.Sprintf("%s response", failure.Provider)
	default:
		return fmt.Sprintf("%s request failed (%s)", failure.Provider, cause)
	}
}

func recoveredRetryText(providerName string, retries int) string {
	return fmt.Sprintf("%s recovered after %s.", providerName, retryCountText(retries))
}

func retryCountText(count int) string {
	if count == 1 {
		return "1 retry"
	}
	return fmt.Sprintf("%d retries", count)
}

func terminalRetryText(failure provider.HTTPRetryFailure, retries, attempts int, totalWait time.Duration,
	result seam.DispatchOutcome, err error, retryable bool) string {
	if failure.Provider == "" && retries > 0 {
		failure = provider.HTTPRetryFailure{Provider: "Provider", Cause: typedCauseType(err)}
	}
	if retries == 0 {
		return ""
	}
	if err == nil && result.TerminalEventType == seam.StreamMessageCompleted {
		return recoveredRetryText(failure.Provider, retries)
	}
	if retryable {
		return stoppedRetryText(failure, attempts, totalWait, "the retry limit or time budget was reached")
	}
	return stoppedRetryText(failure, attempts, totalWait, "the final provider result was not retryable")
}

func stoppedRetryText(failure provider.HTTPRetryFailure, attempts int, totalWait time.Duration, reason string) string {
	return fmt.Sprintf("%s retry stopped after %d attempts and %s total wait because %s.", retryFailureName(failure), attempts, retryDuration(totalWait), reason)
}

func retryStopReason(cause string, failure provider.HTTPRetryFailure, delay time.Duration) string {
	if cause == "retry_count_exhausted" {
		return "the retry limit was reached"
	}
	if failure.RetryAfterMS != nil && delay == 0 {
		return "the provider's requested wait exceeds Gormlin's 60-second retry budget"
	}
	return "the retry time budget was reached"
}

func retryDuration(value time.Duration) string {
	if value < 0 {
		value = 0
	}
	seconds := int(math.Round(value.Seconds()))
	if value > 0 && seconds == 0 {
		seconds = 1
	}
	return fmt.Sprintf("%ds", seconds)
}
