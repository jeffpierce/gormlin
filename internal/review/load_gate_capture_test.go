package review

import (
	"bytes"
	"context"
	"log/slog"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Run review capture is a command: while history loads it refuses at the short
// command bound (2 s) with review_loading, not after the 15 s read wait
// (gormlin_bugs:522 item 4).
func TestCaptureRunReviewRefusesAtTheCommandLoadBound(t *testing.T) {
	var logs bytes.Buffer
	log := slog.New(slog.NewTextHandler(&logs, nil))
	store := &Store{book: newBook(lazyFixture(t, "", "proposed"), log), log: log}
	host, err := NewHostWithCoAuthors(context.Background(), store, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer host.Close()
	release, started := make(chan struct{}), make(chan struct{})
	loadDone := make(chan error, 1)
	go func() {
		loadDone <- store.book.gate.run(func() error {
			close(started)
			<-release
			return store.book.locked(func() error { return nil })
		})
	}()
	<-started

	ctx, cancel := context.WithTimeout(context.Background(), 6*time.Second)
	defer cancel()
	begun := time.Now()
	_, err = store.CaptureRunReview(ctx, seam.SurfaceEndpoint{EndpointID: "endpoint", PrincipalID: "p", HostID: "host"},
		seam.RunReviewCaptureCommand{CommandID: "capture-1", SourceSet: seam.RunReviewSetRef{
			RunID: "run1", SnapshotID: "snap", SourceSetID: "set", CatalogRevision: 1, Digest: strings.Repeat("a", 64)}})
	waited := time.Since(begun)
	close(release)
	if loadErr := <-loadDone; loadErr != nil {
		t.Fatal(loadErr)
	}
	if !IsLoading(err) || waited > 4*time.Second {
		t.Fatalf("capture after %s returned %v; want the review_loading refusal at the %s command bound", waited, err, commandWaitBound)
	}
	if got := logs.String(); !strings.Contains(got, "review history load wait expired") || !strings.Contains(got, "caller=Store.CaptureRunReview") {
		t.Fatalf("capture wait expiry not logged with its caller: %s", got)
	}
}
