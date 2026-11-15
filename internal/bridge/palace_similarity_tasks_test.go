package bridge

import (
	"context"
	"errors"
	"io"
	"log/slog"
	"net"
	"net/http"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

type blockingSimilarity struct{ entered chan struct{} }

func (s *blockingSimilarity) SimilarityNeighbors(ctx context.Context, _ seam.PalaceSimilarityNeighborsRequest) (seam.PalaceSimilarityNeighborsReply, error) {
	close(s.entered)
	<-ctx.Done()
	return seam.PalaceSimilarityNeighborsReply{}, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "translated cancellation"}
}
func (*blockingSimilarity) SimilarityStats(context.Context, seam.PalaceSimilarityStatsRequest) (seam.PalaceSimilarityStatsReply, error) {
	return seam.PalaceSimilarityStatsReply{}, nil
}

func TestSimilarityTaskBridgeStop(t *testing.T) {
	prior := http.DefaultTransport
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network forbidden in similarity bridge test")
	}}
	t.Cleanup(func() { http.DefaultTransport = prior })
	lanes := NewLanes(slog.New(slog.NewTextHandler(io.Discard, nil)))
	page := &fakePageChannel{}
	service := &blockingSimilarity{entered: make(chan struct{})}
	router := Attach(page, Deps{Lanes: lanes, PalaceSimilarity: service})
	page.invoke(string(KindCommand), rawEnvelope(t, SchemaPalaceSimilarityTask, "start-corr", map[string]any{
		"action": "start", "operation_id": "op", "neighbors": map[string]any{"database": "synthetic", "memory_id": 1},
	}))
	select {
	case <-service.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("service did not start")
	}
	page.invoke(string(KindCommand), rawEnvelope(t, SchemaPalaceSimilarityTask, "stop-corr", map[string]any{"action": "stop", "operation_id": "op"}))
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		if value, ok := router.taskOwner().observe("op", "read"); ok && value.State == "cancelled" {
			ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
			defer cancel()
			if err := lanes.Close(ctx); err != nil {
				t.Fatal(err)
			}
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("stop did not cancel service operation")
}

func TestSimilarityTaskDirectCancellation(t *testing.T) {
	prior := http.DefaultTransport
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network forbidden in similarity bridge test")
	}}
	t.Cleanup(func() { http.DefaultTransport = prior })
	lanes := NewLanes(slog.New(slog.NewTextHandler(io.Discard, nil)))
	page := &fakePageChannel{}
	service := &blockingSimilarity{entered: make(chan struct{})}
	Attach(page, Deps{Lanes: lanes, PalaceSimilarity: service})
	page.invoke(string(KindQuery), rawEnvelope(t, SchemaPalaceSimilarityNeighbors, "direct-corr", map[string]any{"database": "synthetic", "memory_id": 1}))
	select {
	case <-service.entered:
	case <-time.After(3 * time.Second):
		t.Fatal("service did not start")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if err := lanes.Close(ctx); err != nil {
		t.Fatal(err)
	}
	for _, post := range page.snapshot() {
		if reply, ok := post.payload.(errorPayload); ok && reply.CorrelationID == "direct-corr" && reply.Error.Code == seam.CodeCancelled {
			return
		}
	}
	t.Fatal("translated cancellation was not reported as cancelled")
}

// TestSimilarityTaskOwnerLifecycle uses no provider or socket. Install the
// deny-network baseline before constructing the operation owner.
func TestSimilarityTaskOwnerLifecycle(t *testing.T) {
	prior := http.DefaultTransport
	http.DefaultTransport = &http.Transport{DialContext: func(context.Context, string, string) (net.Conn, error) {
		return nil, errors.New("network forbidden in similarity task test")
	}}
	t.Cleanup(func() { http.DefaultTransport = prior })
	parent, cancelParent := context.WithCancel(context.Background())
	defer cancelParent()
	owner := &similarityTasks{items: make(map[string]*similarityTask)}
	item, ctx, ok := owner.reserve(parent, "first")
	if !ok {
		t.Fatal("reserve failed")
	}
	if _, _, ok := owner.reserve(parent, "first"); ok {
		t.Fatal("duplicate identity admitted")
	}
	if got, _ := owner.observe("first", "release"); got.State != "active" {
		t.Fatalf("active release = %q", got.State)
	}
	if got, _ := owner.observe("first", "stop"); got.State != "stopping" || ctx.Err() != context.Canceled {
		t.Fatalf("stop state %q, context %v", got.State, ctx.Err())
	}
	// A successful computation that wins the stop race remains a success.
	result := &seam.PalaceSimilarityNeighborsReply{Database: "test", Total: 7}
	owner.finish("first", item, result, nil, nil)
	if got, ok := owner.observe("first", "read"); !ok || got.State != "complete" || got.Neighbors == nil || got.Neighbors.Total != 7 {
		t.Fatalf("complete result = %+v, %v", got, ok)
	}
	owner.observe("first", "release")
	if _, ok := owner.observe("first", "read"); ok {
		t.Fatal("released result remained")
	}
	failed, _, ok := owner.reserve(parent, "failed")
	if !ok {
		t.Fatal("failure reserve failed")
	}
	owner.finish("failed", failed, nil, nil, seam.TypedError{Code: seam.CodeRouteUnavailable, Message: "The cohort is unavailable."})
	if got, _ := owner.observe("failed", "read"); got.State != "failed" || got.ErrorMessage != "The cohort is unavailable." {
		t.Fatalf("failure observation = %+v", got)
	}
	owner.observe("failed", "release")
	_, ctx, ok = owner.reserve(parent, "second")
	if !ok {
		t.Fatal("second reserve failed")
	}
	cancelParent()
	select {
	case <-ctx.Done():
	case <-time.After(time.Second):
		t.Fatal("epoch did not cancel operation")
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if _, exists := owner.observe("second", "read"); !exists {
			return
		}
		time.Sleep(time.Millisecond)
	}
	t.Fatal("epoch retained disconnected observation")
}
