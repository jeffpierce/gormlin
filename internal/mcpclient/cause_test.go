package mcpclient

import (
	"context"
	"testing"
)

func TestCallFailureCausePreservesDeadlineAndStop(t *testing.T) {
	deadlineCtx, cancelDeadline := context.WithCancelCause(context.Background())
	cancelDeadline(context.DeadlineExceeded)
	if got := callFailureCause(deadlineCtx, context.Canceled); got != "timed_out" {
		t.Fatalf("deadline cause = %q", got)
	}
	stopCtx, cancelStop := context.WithCancelCause(context.Background())
	cancelStop(context.Canceled)
	if got := callFailureCause(stopCtx, context.Canceled); got != "cancelled" {
		t.Fatalf("stop cause = %q", got)
	}
}
