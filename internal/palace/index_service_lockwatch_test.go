package palace

// StartIndex's Store-lock critical section is taken through lockFor, so the
// store lock watch sees it (gormlin_bugs:580).

import (
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// parkHandler pauses the logging goroutine on the index_prepare receipt, which
// StartIndex writes after its reservation and before it takes the Store lock.
type parkHandler struct {
	slog.Handler
	reached chan struct{}
	resume  chan struct{}
}

func (h parkHandler) Handle(ctx context.Context, r slog.Record) error {
	found := false
	r.Attrs(func(a slog.Attr) bool {
		if a.Key == "action" && a.Value.String() == "index_prepare" {
			found = true
		}
		return !found
	})
	if found {
		close(h.reached)
		<-h.resume
	}
	return h.Handler.Handle(ctx, r)
}

func TestStartIndexStoreHoldIsSeenByLockWatch(t *testing.T) {
	ctx := context.Background()
	var logs syncBuffer
	park := parkHandler{Handler: slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}), reached: make(chan struct{}), resume: make(chan struct{})}
	store, err := Open(ctx, t.TempDir(), "main", slog.New(park))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	owner := NewIndexService(ctx, store)
	defer owner.Close()
	store.ConfigureEmbedding(EmbeddingConfig{Revision: 1, OllamaURL: "http://127.0.0.1:1", Model: "test-embed:latest", TimeoutSeconds: 10})

	done := make(chan error, 1)
	go func() {
		_, err := owner.StartIndex(writerCtx(primeAgent), seam.PalaceIndexStart{CommandID: "idx-watch", Database: "main", Mode: "all"})
		done <- err
	}()
	select {
	case <-park.reached:
	case <-time.After(10 * time.Second):
		t.Fatal("StartIndex never reserved its run")
	}
	// Reserved, Store lock not yet taken: hold the service's own lock so
	// StartIndex stalls at its fence on that lock, inside the Store hold.
	owner.mu.Lock()
	close(park.resume)
	time.Sleep(storeLockSlowHold + 300*time.Millisecond)
	owner.mu.Unlock()
	if err := <-done; err != nil {
		t.Fatalf("StartIndex: %v", err)
	}
	out := logs.String()
	if !strings.Contains(out, "palace store lock held over 2 s") || !strings.Contains(out, "held_by=StartIndex") || !strings.Contains(out, "database=main") {
		t.Fatalf("lock watch did not report the StartIndex hold; log:\n%s", out)
	}
}
