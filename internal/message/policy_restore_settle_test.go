package message

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"strings"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

// The restore loop settles every context_summary_failed, including a chunk that
// cannot be framed, and waits only on a real dependency (Prime item 8).
func TestRestoreLoopSettlesSummaryFailuresAndWaitsOnDependencies(t *testing.T) {
	framing := fmt.Errorf("%w: chunk estimates 9000, input budget 4000", errContextSummaryFraming)
	for _, tc := range []struct {
		name   string
		err    error
		settle bool
	}{
		{"unmatched source", summaryResumeMismatch("pending request digest differs"), true},
		{"retired view", retiredSummaryViewFailure("exact-spans-v1"), true},
		{"unqualified budget", unqualifiedSummaryBudgetFailure(), true},
		{"typed later-chunk framing", laterChunkFailure(framing, []seam.OpaqueID{"a1"}), true},
		{"raw framing failure", &contextSummaryFramingFailure{Chunk: 2, SourceOffset: 10, Cause: framing}, true},
		{"raw window too small", fmt.Errorf("prepare: %w", errContextWindowTooSmall), true},
		{"parent checkpoint read", policyUnavailable("policy_summary_parent_checkpoint", "Could not reload", errors.New("store is down")), false},
		{"plain dependency", errors.New("usage store unavailable"), false},
	} {
		if got := heldSummarySettles(tc.err); got != tc.settle {
			t.Fatalf("%s: settles=%v, want %v", tc.name, got, tc.settle)
		}
		job := &dispatchJob{policyResume: &seam.PolicyParkResume{ParkID: "park"}}
		if restoreLoopWaits(job, tc.err) == tc.settle {
			t.Fatalf("%s: the loop would wait=%v", tc.name, !tc.settle)
		}
	}
	// The settled framing failure is a broken held turn: ERROR with its own cause.
	var logs bytes.Buffer
	a := samplingAuthority(&samplingUsage{})
	a.log = slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	job := samplingTurnJob(nil)
	a.logHeldSummaryCannotResume(job, "park", contextPreparationFailure(&contextSummaryFramingFailure{Chunk: 2, Cause: framing}, nil))
	a.logHeldSummaryCannotResume(job, "park", retiredSummaryViewFailure("exact-spans-v1"))
	lines := joinLogLines(logs.String(), "message: held summary cannot resume")
	if len(lines) != 2 || !strings.Contains(lines[0], "level=ERROR") || !strings.Contains(lines[0], "cause=window_too_small") ||
		!strings.Contains(lines[1], "level=INFO") {
		t.Fatalf("held summary receipts: %q", lines)
	}
}

// Prime item 7: the parent-checkpoint read failure is the one wait left; it is
// typed, and the wait's WARN names its step and the store's own cause.
func TestParentCheckpointReadFailureWaitsAndLogsItsCause(t *testing.T) {
	normal := runJoin(t, 8192, func(n int, _ seam.DispatchRequest) bool { return n == 2 }, steadyBrief)
	f := newResumeFixture(t, normal, 2, "unused")
	f.a.store = &failingParentStore{}
	err := f.resume()
	var typed seam.TypedError
	if !errors.As(err, &typed) || typed.Code != seam.CodePolicyUnavailable || typed.UnderlyingCause.Type != "policy_summary_parent_checkpoint" {
		t.Fatalf("store read failure is not the typed dependency: %v", err)
	}
	if !restoreLoopWaits(f.job, err) || len(f.requests) != 0 {
		t.Fatalf("a store read failure must wait without dispatching (requests %d)", len(f.requests))
	}
	ctx, cancel := context.WithCancel(context.Background())
	cancel()
	last := ""
	if waitErr := f.a.waitPolicyDependency(ctx, f.job, "park", err, &last); !errors.Is(waitErr, context.Canceled) {
		t.Fatalf("wait = %v", waitErr)
	}
	lines := joinLogLines(f.logs.String(), "message: policy continuation dependency pending")
	if len(lines) != 1 || !strings.Contains(lines[0], "level=WARN") || !strings.Contains(lines[0], "cause_type=policy_summary_parent_checkpoint") ||
		!strings.Contains(lines[0], "store is down") {
		t.Fatalf("dependency WARN does not carry the real cause: %q", lines)
	}
	t.Logf("%s", lines[0])
}
