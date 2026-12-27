package usage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"runtime"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Measurement and hashing helpers for TestUsageHeap.

func heapSummaryRequest() seam.UsageSummaryRequest {
	start, end := heapWindowStart, heapWindowEnd
	return seam.UsageSummaryRequest{WindowStart: &start, WindowEnd: &end, Limit: 100}
}

func heapMeasureLatest(ctx context.Context, s *Store, runs int) (seam.OpaqueID, uint64, time.Duration, error) {
	if _, err := s.LatestConversationAttempt(ctx, heapConversation); err != nil {
		return "", 0, 0, err
	}
	var id seam.OpaqueID
	alloc, elapsed, err := heapMeasure(runs, func() error {
		view, err := s.LatestConversationAttempt(ctx, heapConversation)
		if err != nil {
			return err
		}
		if view == nil {
			return fmt.Errorf("no attempt for %s", heapConversation)
		}
		id = view.Attribution.AttemptID
		return nil
	})
	return id, alloc, elapsed, err
}

func heapMeasureCapture(ctx context.Context, s *Store, runs int) (seam.UsageSummaryCapture, uint64, time.Duration, error) {
	req := heapSummaryRequest()
	var capture seam.UsageSummaryCapture
	if _, err := s.CaptureSummary(ctx, req); err != nil {
		return capture, 0, 0, err
	}
	alloc, elapsed, err := heapMeasure(runs, func() error {
		next, err := s.CaptureSummary(ctx, req)
		if err != nil {
			return err
		}
		capture = next
		return nil
	})
	return capture, alloc, elapsed, err
}

func heapMeasure(runs int, run func() error) (uint64, time.Duration, error) {
	runtime.GC()
	var before, after runtime.MemStats
	runtime.ReadMemStats(&before)
	started := time.Now()
	for n := 0; n < runs; n++ {
		if err := run(); err != nil {
			return 0, 0, err
		}
	}
	elapsed := time.Since(started)
	runtime.ReadMemStats(&after)
	return after.TotalAlloc - before.TotalAlloc, elapsed, nil
}

func heapSummaryJSON(t *testing.T, capture seam.UsageSummaryCapture) []byte {
	t.Helper()
	summary := capture.Summary
	summary.AsOf = time.Time{}
	summary.Live.AsOf = time.Time{}
	summary.Revision = ""
	raw, err := json.Marshal(summary)
	if err != nil {
		t.Fatalf("usage-heap: marshal summary: %v", err)
	}
	return raw
}

func heapHash(t *testing.T, raw []byte) string {
	t.Helper()
	sum := sha256.Sum256(raw)
	return hex.EncodeToString(sum[:])
}

func heapBucketAttempts(buckets []seam.UsageBucket) int {
	total := 0
	for _, bucket := range buckets {
		total += bucket.Totals.Attempts
	}
	return total
}
