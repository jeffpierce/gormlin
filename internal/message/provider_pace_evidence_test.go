package message

import (
	"context"
	"errors"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// TestProviderPaceWaitKeepsTheEvidenceThatSetIt protects the swarm case: a
// request already streaming when the 429 lands finishes successfully, and a
// shorter 503 lands after it. Neither may relabel the 429's cooldown that the
// next waiter is held by, so the user still sees HTTP 429 and its Retry-After.
func TestProviderPaceWaitKeepsTheEvidenceThatSetIt(t *testing.T) {
	p := newProviderPacer(0)
	key := providerRouteKey{accountID: "account-a", routeID: "route-1"}
	hint := int64(60_000)
	p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: "429",
		ProviderErrorCode: "rate_limit_exceeded", RetryAfterMS: &hint}}}, errors.New("observed HTTP 429"))
	p.observe(key, seam.DispatchOutcome{}, nil)
	if _, delay := p.observe(key, seam.DispatchOutcome{Evidence: []seam.Evidence{{Source: "openai.responses", ProviderStatus: "503"}}},
		errors.New("observed HTTP 503")); delay != time.Second {
		t.Fatalf("503 after a success should start a fresh 1 s backoff, got %s", delay)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	queued := make(chan struct{}, 1)
	done := make(chan error, 1)
	go func() {
		_, _, err := p.waitWithDepth(ctx, key, func(wait providerPaceWait, first bool) {
			p.recordWait("op-after-success", key, time.Now(), wait)
			if first {
				queued <- struct{}{}
			}
		})
		done <- err
	}()
	select {
	case <-queued:
	case <-time.After(time.Second):
		t.Fatal("waiter was not held by the 429 cooldown")
	}
	wait := p.activeWait("op-after-success")
	if wait == nil || wait.Reason != seam.ProviderWaitCooldown || wait.ProviderStatus != 429 ||
		wait.ProviderCause != "qualified_temporary_rate_limit" || wait.DelaySource != "retry_after" ||
		wait.RetryAfterMS == nil || *wait.RetryAfterMS != hint || time.Until(wait.Until) < 50*time.Second {
		t.Fatalf("wait lost the evidence that set it: %+v", wait)
	}
	cancel()
	if err := <-done; !errors.Is(err, context.Canceled) {
		t.Fatalf("cancelled waiter: %v", err)
	}
}
