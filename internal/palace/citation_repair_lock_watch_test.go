package palace

// citation_repair_lock_watch_test.go - the citation repair takes the Store
// lock through lockFor, so the lock watch sees it as op citation_repair.

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// slowErrCtx sleeps once in Err(), which RepairCitations calls inside the
// critical section, so the hold lasts past the watch's 2 s threshold.
type slowErrCtx struct {
	context.Context
	slept bool
}

func (c *slowErrCtx) Err() error {
	if !c.slept {
		c.slept = true
		time.Sleep(storeLockSlowHold + 200*time.Millisecond)
	}
	return c.Context.Err()
}

func TestCitationRepairHoldIsSeenByLockWatch(t *testing.T) {
	var logs syncBuffer
	log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	ctx, store, _ := citationEdgeStore(t, log)
	slow := &slowErrCtx{Context: ctx}
	if _, err := store.RepairCitations(slow, seam.PalaceCitationsRepairRequest{Databases: []string{"prime"}, DryRun: true}); err != nil {
		t.Fatalf("repair: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "palace store lock held over 2 s") || !strings.Contains(out, "held_by=citation_repair") || !strings.Contains(out, "database=prime") {
		t.Fatalf("lock watch did not report the repair hold; log:\n%s", out)
	}
	// The lock is released: a following lock take must not block.
	done := make(chan struct{})
	go func() { store.mu.Lock(); store.mu.Unlock(); close(done) }()
	select {
	case <-done:
	case <-time.After(5 * time.Second):
		t.Fatal("store lock still held after RepairCitations returned")
	}
}
