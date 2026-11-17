//go:build windows

package shell

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/statewatch"
)

const (
	focusQuietWindow = 300 * time.Millisecond
	focusPromptBound = 500 * time.Millisecond
	focusTestRetry   = 20 * time.Millisecond
)

// fakeFocusTarget is a top-level window and shell the test drives: whether it
// is foreground, how each focus attempt ends, and every read and attempt made.
type fakeFocusTarget struct {
	isForeground    atomic.Bool
	foregroundReads atomic.Int64
	attempts        atomic.Int64
	failures        atomic.Int64 // attempts still to refuse
	attempted       chan time.Time
	mu              sync.Mutex
	receipts        []string
}

func (f *fakeFocusTarget) start(t *testing.T, ctx context.Context) (activated chan struct{}, finished chan struct{}) {
	t.Helper()
	f.attempted = make(chan time.Time, 8)
	activated, finished = make(chan struct{}, 1), make(chan struct{})
	wait := initialFocusWait{
		activated: activated,
		done:      make(chan struct{}),
		foreground: func() bool {
			f.foregroundReads.Add(1)
			return f.isForeground.Load()
		},
		contentVisible: func() bool { return false },
		focus: func(context.Context) error {
			f.attempts.Add(1)
			f.attempted <- time.Now()
			if f.failures.Add(-1) >= 0 {
				return errors.New("focus refused")
			}
			return nil
		},
		receipt: func(message string, _ ...any) {
			f.mu.Lock()
			f.receipts = append(f.receipts, message)
			f.mu.Unlock()
		},
		retry: statewatch.Backoff{First: focusTestRetry, Max: focusTestRetry},
	}
	go func() { defer close(finished); wait.run(ctx) }()
	return activated, finished
}

func (f *fakeFocusTarget) sawReceipt(message string) bool {
	f.mu.Lock()
	defer f.mu.Unlock()
	for _, got := range f.receipts {
		if got == message {
			return true
		}
	}
	return false
}

func quietCounters(t *testing.T, what string, counters ...*atomic.Int64) {
	t.Helper()
	start := make([]int64, len(counters))
	for i, c := range counters {
		start[i] = c.Load()
	}
	for deadline := time.Now().Add(focusQuietWindow); time.Now().Before(deadline); time.Sleep(5 * time.Millisecond) {
		for i, c := range counters {
			if got := c.Load(); got != start[i] {
				t.Fatalf("%s: a counter moved from %d to %d", what, start[i], got)
			}
		}
	}
}

func attemptWithin(t *testing.T, f *fakeFocusTarget, since time.Time, what string) time.Duration {
	t.Helper()
	select {
	case at := <-f.attempted:
		latency := at.Sub(since)
		if latency > focusPromptBound {
			t.Fatalf("%s took %v; the bound is %v", what, latency, focusPromptBound)
		}
		return latency
	case <-time.After(5 * time.Second):
		t.Fatal(what)
	}
	return 0
}

// The wait reads nothing while nothing is activated, tries focus promptly on
// an activation of the foreground window, retries a refused focus on its own
// timer, and ends once focus succeeds.
func TestInitialFocusWait_ActivationFocusesAndARefusalRetries(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeFocusTarget{}
	f.failures.Store(1)
	activated, finished := f.start(t, ctx)

	quietCounters(t, "nothing was activated, yet the wait read the foreground", &f.foregroundReads, &f.attempts)

	f.isForeground.Store(true)
	activatedAt := time.Now()
	activated <- struct{}{}
	first := attemptWithin(t, f, activatedAt, "the activation did not lead to a focus attempt")
	retried := attemptWithin(t, f, time.Now(), "the refused focus was not retried without another activation")
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end after focus succeeded")
	}
	if !f.sawReceipt("shell.cef.initial_focus.retry_pending") {
		t.Fatalf("the refusal left no retry receipt: %v", f.receipts)
	}
	if got := f.attempts.Load(); got != 2 {
		t.Fatalf("focus attempts %d, want 2 (one refused, one retried)", got)
	}
	t.Logf("first attempt %v after the activation, retry %v after it; foreground reads %d; receipts %v",
		first, retried, f.foregroundReads.Load(), f.receipts)
}

// An activation while another window holds the foreground is one read and no
// focus attempt, and nothing is read again until the next activation.
func TestInitialFocusWait_NotForegroundWaitsForTheNextActivation(t *testing.T) {
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	f := &fakeFocusTarget{}
	activated, finished := f.start(t, ctx)

	activated <- struct{}{}
	deadline := time.Now().Add(5 * time.Second)
	for f.foregroundReads.Load() != 1 && time.Now().Before(deadline) {
		time.Sleep(5 * time.Millisecond)
	}
	if f.foregroundReads.Load() != 1 || f.attempts.Load() != 0 {
		t.Fatalf("activation behind another window: foreground reads %d, focus attempts %d; want 1 and 0",
			f.foregroundReads.Load(), f.attempts.Load())
	}
	quietCounters(t, "the wait read again with no new activation", &f.foregroundReads, &f.attempts)
	if !f.sawReceipt("shell.cef.initial_focus.not_foreground") {
		t.Fatalf("no receipt for the activation behind another window: %v", f.receipts)
	}

	f.isForeground.Store(true)
	activatedAt := time.Now()
	activated <- struct{}{}
	attemptWithin(t, f, activatedAt, "the next activation did not lead to a focus attempt")
	select {
	case <-finished:
	case <-time.After(5 * time.Second):
		t.Fatal("the wait did not end after focus succeeded")
	}
	cancel()
}
