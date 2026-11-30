//go:build windows

package bridge

import (
	"fmt"
	"testing"

	"github.com/jeffpierce/gormlin/internal/subscriptioncomparison"
	"golang.org/x/sys/windows"
)

// A real Windows sharing violation reaches the bridge reply as the lock sentence,
// without the path, typed as definitely not saved.
func TestChargeRefusalReplyForASharingViolationNamesTheLock(t *testing.T) {
	reply := recordChargeRefusal(t, &subscriptioncomparison.UsageLogRefusalError{
		Cause: fmt.Errorf("open usage/2026-11.jsonl: %w", windows.ERROR_SHARING_VIOLATION),
	})
	const want = "Not saved: the usage log is in use by another program. Retrying is safe."
	if reply.Payload.Message != want || reply.Payload.CauseDetail != subscriptioncomparison.OutcomeNotSaved {
		t.Fatalf("message=%q cause_detail=%q, want %q / %q", reply.Payload.Message, reply.Payload.CauseDetail, want, subscriptioncomparison.OutcomeNotSaved)
	}
}
