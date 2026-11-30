package mcpclient

import (
	"context"
	"testing"
)

// The call's own context decides between a deadline and a stop, whatever
// error the SDK returned (it returns context.Canceled for both).
func TestCallFailureCausePreservesDeadlineAndStop(t *testing.T) {
	deadlineCtx, cancelDeadline := context.WithCancelCause(context.Background())
	cancelDeadline(context.DeadlineExceeded)
	if got := classifyCallFailure(deadlineCtx, wireSnapshot{}, context.Canceled, ""); got.cause.Type != "timed_out" || got.outcome != "timeout" {
		t.Fatalf("deadline end = %+v", got)
	}
	stopCtx, cancelStop := context.WithCancelCause(context.Background())
	cancelStop(context.Canceled)
	if got := classifyCallFailure(stopCtx, wireSnapshot{}, context.Canceled, ""); got.cause.Type != "cancelled" || got.outcome != "cancelled" {
		t.Fatalf("stop end = %+v", got)
	}
}
