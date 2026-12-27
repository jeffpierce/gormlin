package usage

import (
	"context"
	"encoding/json"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// Scratch measurement for the ram-usage contract, item D. This file is
// evidence, not product coverage and not merged: it builds a frozen synthetic
// book, runs the two reads the contract targets, logs allocation bytes,
// elapsed time and a stable JSON hash of the business output, and checks
// counts, order and detached returns. Prime runs it on the base revision and
// on the joined fix and diffs the hash lines. No timing or size threshold
// lives here; the numbers are evidence, never a gate.

const heapRows = 3000

var (
	heapBase         = time.Date(2026, 12, 20, 0, 0, 0, 0, time.UTC)
	heapWindowStart  = heapBase
	heapWindowEnd    = heapBase.Add(60 * time.Hour)
	heapConversation = seam.OpaqueID("conv-a")
)

// heapLadder pins the conversation reader's ordering rules: generation first,
// dispatch ordinal inside one operation, a clock step back that sequence must
// ignore, and one legacy row with no recorded ordinal that sorts older than
// every sequenced row.
var heapLadder = map[int]struct {
	generation, ordinal int
	operation           string
	minute              int
}{
	2950: {3, 1, "op-ladder-3", 2950},
	2951: {4, 1, "op-ladder-4", 2951},
	2952: {4, 1, "op-ladder-4b", 2952},
	2953: {5, 1, "op-ladder-5", 2953},
	2954: {5, 2, "op-ladder-5", 2954},
	2955: {6, 1, "op-ladder-6", 2700},
	2956: {7, 0, "op-ladder-legacy", 2999},
}

type heapRow struct {
	attemptID      seam.OpaqueID
	conversation   seam.OpaqueID
	account        seam.OpaqueID
	bindingAccount seam.OpaqueID
	purpose        string
	admittedAt     time.Time
}

func TestUsageHeap(t *testing.T) {
	ctx := context.Background()
	s, rows := heapStore(t)

	const latestRuns, captureRuns = 10, 3
	latestID, latestAlloc, latestElapsed, err := heapMeasureLatest(ctx, s, latestRuns)
	if err != nil {
		t.Fatalf("usage-heap: latest conversation attempt: %v", err)
	}
	capture, captureAlloc, captureElapsed, err := heapMeasureCapture(ctx, s, captureRuns)
	if err != nil {
		t.Fatalf("usage-heap: capture summary: %v", err)
	}
	latestMS := float64(latestElapsed) / float64(time.Millisecond)
	captureMS := float64(captureElapsed) / float64(time.Millisecond)
	t.Logf("usage-heap: rows=%d window=%s..%s conversation=%s", len(rows),
		heapWindowStart.Format(time.RFC3339), heapWindowEnd.Format(time.RFC3339), heapConversation)
	t.Logf("usage-heap: latest_conversation_attempt runs=%d alloc_total=%d alloc_per_run=%d elapsed_total_ms=%.2f elapsed_per_run_ms=%.2f id=%s",
		latestRuns, latestAlloc, latestAlloc/uint64(latestRuns), latestMS, latestMS/float64(latestRuns), latestID)
	t.Logf("usage-heap: capture_summary runs=%d alloc_total=%d alloc_per_run=%d elapsed_total_ms=%.2f elapsed_per_run_ms=%.2f",
		captureRuns, captureAlloc, captureAlloc/uint64(captureRuns), captureMS, captureMS/float64(captureRuns))

	summary := capture.Summary
	if len(capture.Attempts) != heapRows {
		t.Errorf("usage-heap: capture attempts=%d want=%d", len(capture.Attempts), heapRows)
	}
	if len(summary.Attempts) != 100 || summary.NextCursor == "" {
		t.Errorf("usage-heap: page rows=%d cursor=%q want 100 and a cursor", len(summary.Attempts), summary.NextCursor)
	}
	if summary.Totals.Attempts != heapRows {
		t.Errorf("usage-heap: totals attempts=%d want=%d", summary.Totals.Attempts, heapRows)
	}
	if got := heapBucketAttempts(summary.Buckets); got != heapRows {
		t.Errorf("usage-heap: buckets attempts=%d want=%d", got, heapRows)
	}
	for _, axis := range []struct {
		name   string
		groups []seam.UsageGroup
	}{
		{"providers", summary.Providers}, {"agents", summary.Agents},
		{"sessions", summary.Sessions}, {"lanes", summary.Lanes},
	} {
		total := 0
		for _, group := range axis.groups {
			if got := heapBucketAttempts(group.Buckets); got != group.Totals.Attempts {
				t.Errorf("usage-heap: %s group %q buckets=%d totals=%d", axis.name, group.ID, got, group.Totals.Attempts)
			}
			total += group.Totals.Attempts
		}
		if total != heapRows {
			t.Errorf("usage-heap: %s attempts=%d want=%d", axis.name, total, heapRows)
		}
	}
	if len(summary.Allowances) == 0 {
		t.Errorf("usage-heap: no allowance accounts; the subscription rows were not read")
	}
	for _, allowance := range summary.Allowances {
		if allowance.Allowance == nil || allowance.AccountLabel == "" {
			t.Errorf("usage-heap: allowance account %q label=%q allowance=%v", allowance.AccountID, allowance.AccountLabel, allowance.Allowance)
		}
	}
	t.Logf("usage-heap: capture counts attempts=%d page=%d buckets=%d providers=%d agents=%d sessions=%d lanes=%d allowances=%d",
		summary.Totals.Attempts, len(summary.Attempts), len(summary.Buckets), len(summary.Providers),
		len(summary.Agents), len(summary.Sessions), len(summary.Lanes), len(summary.Allowances))

	summarySHA := heapHash(t, heapSummaryJSON(t, capture))
	attemptsJSON, err := json.Marshal(capture.Attempts)
	if err != nil {
		t.Fatalf("usage-heap: marshal capture attempts: %v", err)
	}
	attemptsSHA := heapHash(t, attemptsJSON)
	t.Logf("usage-heap: capture.summary sha256=%s", summarySHA)
	t.Logf("usage-heap: capture.attempts sha256=%s count=%d", attemptsSHA, len(capture.Attempts))

	latest, err := s.LatestConversationAttempt(ctx, heapConversation)
	if err != nil || latest == nil {
		t.Fatalf("usage-heap: latest view: %v", err)
	}
	latestJSON, err := json.Marshal(*latest)
	if err != nil {
		t.Fatalf("usage-heap: marshal latest view: %v", err)
	}
	t.Logf("usage-heap: latest view sha256=%s id=%s", heapHash(t, latestJSON), latest.Attribution.AttemptID)

	again, err := s.CaptureSummary(ctx, heapSummaryRequest())
	if err != nil {
		t.Fatalf("usage-heap: repeat capture: %v", err)
	}
	againAttempts, err := json.Marshal(again.Attempts)
	if err != nil {
		t.Fatalf("usage-heap: marshal repeat attempts: %v", err)
	}
	if got := heapHash(t, heapSummaryJSON(t, again)); got != summarySHA {
		t.Errorf("usage-heap: summary capture is not deterministic: %s != %s", got, summarySHA)
	}
	if got := heapHash(t, againAttempts); got != attemptsSHA {
		t.Errorf("usage-heap: capture attempts are not deterministic: %s != %s", got, attemptsSHA)
	}

	wantPrefix := []seam.OpaqueID{
		"attempt-2955", "attempt-2954", "attempt-2953",
		"attempt-2952", "attempt-2951", "attempt-2950",
	}
	recent, err := s.RecentConversationAttempts(ctx, heapConversation, len(wantPrefix))
	if err != nil {
		t.Fatalf("usage-heap: recent conversation attempts: %v", err)
	}
	if len(recent) != len(wantPrefix) {
		t.Errorf("usage-heap: recent conversation rows=%d want=%d", len(recent), len(wantPrefix))
	}
	for i := 0; i < len(recent) && i < len(wantPrefix); i++ {
		if got := recent[i].Attribution.AttemptID; got != wantPrefix[i] {
			t.Errorf("usage-heap: recent conversation row %d=%s want=%s", i, got, wantPrefix[i])
		}
	}
	if latest.Attribution.AttemptID != wantPrefix[0] {
		t.Errorf("usage-heap: latest=%s want=%s", latest.Attribution.AttemptID, wantPrefix[0])
	}
	wantCount := 0
	for _, row := range rows {
		if row.conversation == heapConversation && row.purpose == "" {
			wantCount++
		}
	}
	all, err := s.RecentConversationAttempts(ctx, heapConversation, heapRows+1)
	if err != nil {
		t.Fatalf("usage-heap: full conversation list: %v", err)
	}
	if len(all) != wantCount {
		t.Errorf("usage-heap: conversation rows=%d want=%d", len(all), wantCount)
	}
	legacy := seam.OpaqueID("attempt-2956")
	if len(all) > 0 && all[len(all)-1].Attribution.AttemptID != legacy {
		t.Errorf("usage-heap: legacy row last=%s want=%s", all[len(all)-1].Attribution.AttemptID, legacy)
	}
	t.Logf("usage-heap: conversation rows=%d sequenced_prefix=%v legacy_last=%s", len(all), wantPrefix, legacy)

	heapCheckAccounts(t, s, rows)
	heapCheckDetached(t, s)
}
