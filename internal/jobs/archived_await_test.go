package jobs

import (
	"context"
	"fmt"
	"testing"
	"time"
)

// A caller that must see the archive waits for the warm-up (starting it if none runs) and then finds every archived
// job in memory; a cold archive is not read under that caller's own deadline.
func TestAwaitArchivedWarmReadsTheArchiveThenReturns(t *testing.T) {
	r := newArchiveRig(t)
	for i := 0; i < 4; i++ {
		id := fmt.Sprintf("old%d", i)
		r.command(id, "run1", i)
		if err := r.h.Jobs.Archive(id); err != nil {
			t.Fatal(err)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	unread, left, err := r.s.AwaitArchivedWarm(ctx)
	if err != nil || unread != 4 || left != 0 {
		t.Fatalf("AwaitArchivedWarm = unread %d left %d err %v, want 4 0 nil", unread, left, err)
	}
	if _, stillUnread, _ := r.s.archivedCached(ctx); stillUnread != 0 {
		t.Fatalf("%d archived jobs are still unread after the wait", stillUnread)
	}
	if unread, left, err = r.s.AwaitArchivedWarm(ctx); err != nil || unread != 0 || left != 0 {
		t.Fatalf("a warm archive must return at once: unread %d left %d err %v", unread, left, err)
	}
}

func TestAwaitArchivedWarmEndsWithItsContext(t *testing.T) {
	r := newArchiveRig(t)
	r.command("old", "run1", 0)
	if err := r.h.Jobs.Archive("old"); err != nil {
		t.Fatal(err)
	}
	r.s.archived.warming.Store(true) // a warm-up that never ends
	ctx, cancel := context.WithTimeout(context.Background(), 300*time.Millisecond)
	defer cancel()
	if _, _, err := r.s.AwaitArchivedWarm(ctx); err == nil {
		t.Fatal("the wait must end with its context")
	}
}
