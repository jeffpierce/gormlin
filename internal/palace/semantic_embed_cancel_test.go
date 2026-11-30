package palace

// Senior re-review of 3707bd181, medium: a direct operator semantic embed could
// commit after its caller cancelled while the attempt waited for the Store
// lock. The pre-lock check cannot see a cancellation that arrives during that
// wait, so the commit now checks the caller under the lock it writes under.
//
// That window is unschedulable from a test, so embeddingCommitLockWaited runs
// in it: the cancellation below arrives exactly where the review found the
// gap, and the assertion is that nothing was written.
//
// Package-level proof only. The live witness is a cancelled embed from Admin ›
// Memory (see the task report), not this test.

import (
	"context"
	"errors"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestOperatorEmbedCancelledAwaitingTheCommitLockDoesNotCommit(t *testing.T) {
	f := newDimsFixture(t, 3)
	ids := f.seed(t, 0) // no stored vector, so a commit would be visible
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	previous := embeddingCommitLockWaited
	embeddingCommitLockWaited = func(context.Context) { cancel() }
	t.Cleanup(func() { embeddingCommitLockWaited = previous })

	receipt, err := f.store.EmbedMemory(ctx, seam.PalaceEmbedRequest{CommandID: "operator-cancel", Database: "main", MemoryID: ids[0]})
	if !errors.Is(err, context.Canceled) || receipt.SourceUpdatedAt != "" || receipt.InputSHA256 != "" || receipt.SkipCause != "" {
		t.Fatalf("embed across the commit lock = %+v, %v; want cancellation and no receipt", receipt, err)
	}
	if n := f.vectorLen(t, ids[0]); n != 0 {
		t.Fatalf("cancelled embed stored a %d-dimension vector", n)
	}
	if !strings.Contains(f.logs.String(), `"cause":"caller_cancelled"`) || !strings.Contains(f.logs.String(), `"outcome":"skipped"`) {
		t.Fatalf("the refused commit did not record its cause: %s", f.logs.String())
	}
}
