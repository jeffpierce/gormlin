package goals

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/homes/homestest"
	"github.com/jeffpierce/gormlin/internal/seam"
)

// flushLog records the "goal usage attribution flushed" lines.
type flushLog struct {
	mu    sync.Mutex
	lines []map[string]any
}

func (f *flushLog) Enabled(context.Context, slog.Level) bool { return true }
func (f *flushLog) WithAttrs([]slog.Attr) slog.Handler       { return f }
func (f *flushLog) WithGroup(string) slog.Handler            { return f }
func (f *flushLog) Handle(_ context.Context, r slog.Record) error {
	if r.Message != "goal usage attribution flushed" {
		return nil
	}
	line := map[string]any{}
	r.Attrs(func(a slog.Attr) bool { line[a.Key] = a.Value.Any(); return true })
	f.mu.Lock()
	f.lines = append(f.lines, line)
	f.mu.Unlock()
	return nil
}
func attemptsOf(line map[string]any) int64 { n, _ := line["attempts"].(int64); return n }
func (f *flushLog) count() int             { f.mu.Lock(); defer f.mu.Unlock(); return len(f.lines) }

func attributionStore(t *testing.T, every time.Duration) (*Store, *homes.Homes, *flushLog) {
	t.Helper()
	old := attributionFlushEvery
	attributionFlushEvery = every
	t.Cleanup(func() { attributionFlushEvery = old })
	h, err := homestest.Open(t, t.TempDir(), nil)
	if err != nil {
		t.Fatal(err)
	}
	rec := &flushLog{}
	return NewStore(h, originalTarget{}, slog.New(rec)), h, rec
}

func membershipsOnDisk(t *testing.T, h *homes.Homes, id seam.OpaqueID) int {
	t.Helper()
	job, err := h.Jobs.Read(string(id))
	if err != nil {
		t.Fatal(err)
	}
	// What a process starting now would read: the goal file and its sidecar, not this store's memory.
	g, err := decodeGoal(job)
	if err == nil {
		err = newHistoryStore(h.Files, nil).attach(g, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(g.body.Memberships)
}

// N attempts are N in-memory attributions and ceil(N/batch) goal writes. Budgets and usage views read through
// the staged rows, a shutdown flush writes them all in one write, and a store reopened on the same files sees them.
func TestUsageAttributionIsBatchedVisibleAndFlushedAtShutdown(t *testing.T) {
	ctx := context.Background()
	s, h, rec := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-batch")
	const n = 40
	for i := range n {
		if err := s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, seam.OpaqueID(fmt.Sprintf("attempt-%d", i)), "primary"); err != nil {
			t.Fatal(err)
		}
	}
	if got := membershipsOnDisk(t, h, goal.GoalID); got != 0 || rec.count() != 0 {
		t.Fatalf("attempts wrote the goal: %d rows on disk, %d flush lines; they should wait in memory", got, rec.count())
	}
	ev, err := s.ReadGoalWorkEvidence(ctx, "p", goal.GoalID)
	if err != nil || ev.Memberships != n {
		t.Fatalf("budget evidence sees %d memberships (err %v), want %d unflushed ones", ev.Memberships, err, n)
	}
	// The usage view the budget and accounting code read lists them too.
	reply, err := s.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Projection: seam.GoalReadDetail})
	if err != nil || len(reply.Goals) != 1 || len(reply.Goals[0].UsageMemberships) != n {
		t.Fatalf("goal view lists %d usage memberships (err %v), want %d unflushed ones", len(reply.Goals[0].UsageMemberships), err, n)
	}
	if err = s.FlushAttribution("shutdown"); err != nil {
		t.Fatal(err)
	}
	if rec.count() != 1 || attemptsOf(rec.lines[0]) != n || rec.lines[0]["goal_id"] != string(goal.GoalID) || rec.lines[0]["trigger"] != "shutdown" {
		t.Fatalf("flush lines = %v, want one line for %d attempts", rec.lines, n)
	}
	if got := membershipsOnDisk(t, h, goal.GoalID); got != n {
		t.Fatalf("shutdown flush left %d rows on disk, want %d", got, n)
	}
	if err = s.FlushAttribution("shutdown"); err != nil || rec.count() != 1 {
		t.Fatalf("flushing nothing wrote again: err %v, %d lines", err, rec.count())
	}
	reopened := NewStore(h, originalTarget{}, nil)
	if ev, err = reopened.ReadGoalWorkEvidence(ctx, "p", goal.GoalID); err != nil || ev.Memberships != n {
		t.Fatalf("reopened store sees %d memberships (err %v), want %d", ev.Memberships, err, n)
	}
}

// The flush interval bounds the writes: attempts inside one interval are one write.
func TestUsageAttributionFlushesOncePerInterval(t *testing.T) {
	ctx := context.Background()
	s, h, rec := attributionStore(t, 80*time.Millisecond)
	goal := lockTestCreate(t, s, "conv-interval")
	for i := range 10 {
		if err := s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, seam.OpaqueID(fmt.Sprintf("a-%d", i)), "delegated"); err != nil {
			t.Fatal(err)
		}
	}
	deadline := time.Now().Add(5 * time.Second)
	for rec.count() == 0 && time.Now().Before(deadline) {
		time.Sleep(10 * time.Millisecond)
	}
	time.Sleep(250 * time.Millisecond)
	if rec.count() != 1 || attemptsOf(rec.lines[0]) != 10 || rec.lines[0]["trigger"] != "interval" {
		t.Fatalf("flush lines = %v, want one interval flush of 10 attempts", rec.lines)
	}
	if got := membershipsOnDisk(t, h, goal.GoalID); got != 10 {
		t.Fatalf("%d rows on disk, want 10", got)
	}
}

// Any other save of the goal (a boundary decision, a pause) writes the staged rows with it.
func TestStagedUsageRidesAlongWithTheGoalsNextSave(t *testing.T) {
	ctx := context.Background()
	s, h, rec := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-ride")
	if err := s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, "attempt-1", "primary"); err != nil {
		t.Fatal(err)
	}
	if _, err := s.EvaluateGoalBoundary(ctx, seam.GoalContinuationObservation{GoalID: goal.GoalID, BoundaryOperationID: "op-1"}); err != nil {
		t.Fatal(err)
	}
	if got := membershipsOnDisk(t, h, goal.GoalID); got != 1 {
		t.Fatalf("boundary save left %d rows on disk, want 1", got)
	}
	if rec.count() != 1 || rec.lines[0]["trigger"] != "goal_write" {
		t.Fatalf("flush lines = %v, want one goal_write flush", rec.lines)
	}
	if err := s.FlushAttribution("shutdown"); err != nil || rec.count() != 1 {
		t.Fatalf("a settled row was flushed again: err %v, %d lines", err, rec.count())
	}
}

// The index decides ownership: the same attempt again is a no-op, a different revision, role or goal is a
// conflict that stays unallocated, and none of it needs a goal decoded to find the owner.
func TestUsageAttributionConflictsAreDecidedFromTheIndex(t *testing.T) {
	ctx := context.Background()
	s, _, _ := attributionStore(t, time.Hour)
	a, b := lockTestCreate(t, s, "conv-a"), lockTestCreate(t, s, "conv-b")
	if err := s.AttributeUsageAttempt(ctx, a.GoalID, a.Revision, "shared", "primary"); err != nil {
		t.Fatal(err)
	}
	if err := s.AttributeUsageAttempt(ctx, a.GoalID, a.Revision, "shared", "primary"); err != nil {
		t.Fatalf("the same attribution again must succeed: %v", err)
	}
	if err := s.AttributeUsageAttempt(ctx, b.GoalID, b.Revision, "shared", "primary"); err == nil {
		t.Fatal("an attempt owned by another goal was attributed again")
	}
	if err := s.AttributeUsageAttempt(ctx, a.GoalID, a.Revision, "shared", "delegated"); err == nil {
		t.Fatal("an attempt owned with another role was attributed again")
	}
	if err := s.AttributeUsageAttempt(ctx, a.GoalID, 99, "other", "primary"); err == nil {
		t.Fatal("an attribution at a revision the goal does not have was accepted")
	}
	if err := s.AttributeUsageAttempt(ctx, "no-such-goal", 1, "other", "primary"); err == nil {
		t.Fatal("an attribution to a missing goal was accepted")
	}
	ev, err := s.ReadGoalWorkEvidence(ctx, "p", a.GoalID)
	if err != nil || ev.Memberships != 1 || ev.Unallocated != 1 {
		t.Fatalf("goal A evidence = %+v (err %v), want 1 membership and 1 unallocated conflict (the role change)", ev, err)
	}
	if ev, err = s.ReadGoalWorkEvidence(ctx, "p", b.GoalID); err != nil || ev.Memberships != 0 || ev.Unallocated != 1 {
		t.Fatalf("goal B evidence = %+v (err %v), want 0 memberships and 1 unallocated conflict", ev, err)
	}
}

// A store that starts after a restart builds the index from the files and still refuses to double-attribute.
func TestAttributionIndexIsBuiltFromWhatTheFilesHold(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, time.Hour)
	a, b := lockTestCreate(t, s, "conv-a"), lockTestCreate(t, s, "conv-b")
	if err := s.AttributeUsageAttempt(ctx, a.GoalID, a.Revision, "kept", "primary"); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushAttribution("shutdown"); err != nil {
		t.Fatal(err)
	}
	next := NewStore(h, originalTarget{}, nil)
	if err := next.AttributeUsageAttempt(ctx, b.GoalID, b.Revision, "kept", "primary"); err == nil {
		t.Fatal("a restarted store attributed an attempt a file already holds to another goal")
	}
	if err := next.AttributeUsageAttempt(ctx, a.GoalID, a.Revision, "kept", "primary"); err != nil {
		t.Fatalf("the owner's repeat after a restart must succeed: %v", err)
	}
}

func unallocatedOnDisk(t *testing.T, h *homes.Homes, id seam.OpaqueID) int {
	t.Helper()
	job, err := h.Jobs.Read(string(id))
	if err != nil {
		t.Fatal(err)
	}
	g, err := decodeGoal(job)
	if err == nil {
		err = newHistoryStore(h.Files, nil).attach(g, false)
	}
	if err != nil {
		t.Fatal(err)
	}
	return len(g.body.Unallocated)
}

// An unallocated attempt whose write fails is not lost and does not leave the
// goal reading complete: readers see it at once, and it is written once the
// write works again. Only a goal that no longer exists refuses it.
func TestFailedUnallocatedWriteReadsPartialAndIsWrittenLater(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, 40*time.Millisecond)
	goal := lockTestCreate(t, s, "conv-unalloc-fault")
	var mu sync.Mutex
	failing := true
	saveFault = func(id seam.OpaqueID) error {
		mu.Lock()
		defer mu.Unlock()
		if failing && id == goal.GoalID {
			return fmt.Errorf("disk full")
		}
		return nil
	}
	t.Cleanup(func() { saveFault = nil })
	if err := s.RecordUnallocatedUsageAttempt(ctx, goal.GoalID, "attempt-lost", "goal_usage_attribution_failed"); err != nil {
		t.Fatalf("a failed write was refused instead of kept: %v", err)
	}
	if got := unallocatedOnDisk(t, h, goal.GoalID); got != 0 {
		t.Fatalf("the failing write reached disk: %d rows", got)
	}
	if ev, err := s.ReadGoalWorkEvidence(ctx, "p", goal.GoalID); err != nil || ev.Unallocated != 1 {
		t.Fatalf("budget evidence sees %d unallocated (err %v), want the kept one", ev.Unallocated, err)
	}
	mu.Lock()
	failing = false
	mu.Unlock()
	// Wait for the store to settle the row, then read the files once: a second
	// reader of the files while a save is under way would cut the line that save
	// just appended as an unfinished save (history_entry.go loadSidecar).
	deadline := time.Now().Add(5 * time.Second)
	for {
		s.attr.mu.Lock()
		left := len(s.attr.unalloc[goal.GoalID])
		s.attr.mu.Unlock()
		if left == 0 {
			break
		}
		if time.Now().After(deadline) {
			t.Fatal("the kept unallocated attempt was never written")
		}
		time.Sleep(20 * time.Millisecond)
	}
	if got := unallocatedOnDisk(t, h, goal.GoalID); got != 1 {
		t.Fatalf("after the write: %d unallocated rows on disk, want 1", got)
	}
	if ev, err := s.ReadGoalWorkEvidence(ctx, "p", goal.GoalID); err != nil || ev.Unallocated != 1 {
		t.Fatalf("after the write: %d unallocated (err %v), want exactly 1", ev.Unallocated, err)
	}
	if err := s.RecordUnallocatedUsageAttempt(ctx, "no-such-goal", "attempt-x", "why"); err == nil {
		t.Fatal("an unallocated attempt for a missing goal was accepted")
	}
}
