package goals

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jeffpierce/gormlin/internal/homes"
	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func fileBytes(t *testing.T, h *homes.Homes, id seam.OpaqueID) int {
	t.Helper()
	job, err := h.Jobs.Read(string(id))
	if err != nil {
		t.Fatal(err)
	}
	return len(job.Body)
}

func sidecarBytes(t *testing.T, h *homes.Homes, id seam.OpaqueID) int64 {
	t.Helper()
	info, err := os.Stat(filepath.Join(h.Files.Root(), jobfiles.KindFolder(KindGoal), string(id)+HistoryExt))
	if err != nil {
		t.Fatal(err)
	}
	return info.Size()
}

func reportProgress(t *testing.T, s *Store, goal seam.GoalReceipt, n int) {
	t.Helper()
	agent := seam.GoalCommandContext{Actor: seam.GoalActorPrimaryAgent, PrincipalID: "p", SourceOperationID: "op"}
	rev := goal.Revision
	if _, err := s.ApplyGoal(context.Background(), seam.GoalCommand{SchemaVersion: seam.SchemaGoalsApply, CommandID: seam.OpaqueID(fmt.Sprintf("progress-%d", n)),
		Action: seam.GoalProgressAction, GoalID: goal.GoalID, GoalRevision: rev, Progress: &seam.GoalProgress{Summary: fmt.Sprintf("step %d", n)}}, agent); err != nil {
		t.Fatalf("progress %d: %v", n, err)
	}
}

// A goal that has attributed thousands of usage attempts keeps a goal file of a few KB; the attempts are lines in
// the sidecar, flushing them appends, and a store started later reads every one back.
func TestGoalFileStaysSmallWith5000AttributedAttempts(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-small")
	for i := range 5000 {
		if err := s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, seam.OpaqueID(fmt.Sprintf("attempt-%d", i)), "primary"); err != nil {
			t.Fatal(err)
		}
	}
	if err := s.FlushAttribution("shutdown"); err != nil {
		t.Fatal(err)
	}
	if size := fileBytes(t, h, goal.GoalID); size > 20<<10 {
		t.Fatalf("goal file is %d bytes with 5000 attributed attempts, want under 20 KB", size)
	}
	if got := membershipsOnDisk(t, h, goal.GoalID); got != 5000 {
		t.Fatalf("a fresh read finds %d memberships, want 5000", got)
	}
	before := sidecarBytes(t, h, goal.GoalID)
	if err := s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, "attempt-last", "primary"); err != nil {
		t.Fatal(err)
	}
	if err := s.FlushAttribution("interval"); err != nil {
		t.Fatal(err)
	}
	if grew := sidecarBytes(t, h, goal.GoalID) - before; grew <= 0 || grew > 400 {
		t.Fatalf("one more attempt appended %d bytes, want one short line", grew)
	}
	reopened := NewStore(h, originalTarget{}, nil)
	if ev, err := reopened.ReadGoalWorkEvidence(ctx, "p", goal.GoalID); err != nil || ev.Memberships != 5001 {
		t.Fatalf("reopened store sees %d memberships (err %v), want 5001", ev.Memberships, err)
	}
}

// What a write costs is the change: the same progress report appends the same bytes and writes the same goal
// file whether the goal has 10 attempts or 5000 behind it.
func TestGoalWriteCostDoesNotGrowWithHistory(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-cost")
	cost := func(n int) (appended int64, file int) {
		before := sidecarBytes(t, h, goal.GoalID)
		reportProgress(t, s, goal, n)
		return sidecarBytes(t, h, goal.GoalID) - before, fileBytes(t, h, goal.GoalID)
	}
	reportProgress(t, s, goal, 0)
	for i := range 10 {
		_ = s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, seam.OpaqueID(fmt.Sprintf("a-%d", i)), "primary")
	}
	_ = s.FlushAttribution("test")
	smallAppend, smallFile := cost(1)
	for i := 10; i < 5000; i++ {
		_ = s.AttributeUsageAttempt(ctx, goal.GoalID, goal.Revision, seam.OpaqueID(fmt.Sprintf("a-%d", i)), "primary")
	}
	_ = s.FlushAttribution("test")
	bigAppend, bigFile := cost(2)
	if smallAppend <= 0 || bigAppend > smallAppend+700 || bigFile > smallFile+100 {
		t.Fatalf("a progress write appended %d bytes / file %d with 10 attempts behind it, but %d / %d with 5000 (once flushed)", smallAppend, smallFile, bigAppend, bigFile)
	}
	if again, _ := cost(3); again > smallAppend+200 {
		t.Fatalf("a write after the history grew appended %d bytes, want about %d", again, smallAppend)
	}
}

// legacyGoalFile writes the goal the way older builds did: every history list inline in the goal file, no sidecar.
// The attributed repairs are the ~1 KB records of those builds, one per attempt.
func legacyGoalFile(t *testing.T, h *homes.Homes, g *goal, attempts int) {
	t.Helper()
	at := time.Now().UTC().Add(-time.Hour)
	g.body.Memberships, g.body.Repairs = nil, nil
	for i := range attempts {
		observed := at.Add(time.Duration(i) * time.Second)
		attempt := seam.OpaqueID(fmt.Sprintf("legacy-%d", i))
		g.body.Memberships = append(g.body.Memberships, membershipRecord{AttemptID: attempt, GoalRevision: 1, WorkRole: "delegated", LinkedAt: observed})
		g.body.Repairs = append(g.body.Repairs, seam.GoalUsageAttributionRepair{AttemptID: attempt, Disposition: "attributed", ObservedAt: observed,
			Candidate: seam.GoalChildAttributionCandidate{GoalID: g.id(), GoalRevision: 1, WorkOriginID: "origin-1", ParentOperationID: "parent-op"},
			Source:    seam.GoalChildWorkSource{OperationID: "child-op", OriginKind: "child"}})
	}
	g.body.Repairs = append(g.body.Repairs, seam.GoalUsageAttributionRepair{Disposition: "incomplete", Cause: "kept", ObservedAt: at,
		Candidate: seam.GoalChildAttributionCandidate{GoalID: g.id(), WorkOriginID: "origin-2"}})
	var inline struct {
		goalBody
		goalHistory
	}
	inline.goalBody, inline.goalHistory = g.body, g.body.goalHistory
	raw, err := json.Marshal(inline)
	if err != nil {
		t.Fatal(err)
	}
	job, err := g.encode()
	if err != nil {
		t.Fatal(err)
	}
	job.Body = raw
	if err = h.Jobs.Write(job); err != nil {
		t.Fatal(err)
	}
	_ = os.Remove(filepath.Join(h.Files.Root(), jobfiles.KindFolder(KindGoal), string(g.id())+HistoryExt))
}

// An older goal file that holds its history inline is split once: the file becomes small, the history moves to
// the sidecar with the same records, the 'attributed' repair copies are not carried over but their source operation
// is folded into the memberships, and every history page reads the same as before.
func TestLegacyGoalFileIsSplitOnFirstSave(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-legacy")
	reportProgress(t, s, goal, 1)
	g, err := s.load(goal.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	legacyGoalFile(t, h, g, 300)
	legacySize := fileBytes(t, h, goal.GoalID)
	if legacySize < 100<<10 {
		t.Fatalf("fixture goal file is only %d bytes", legacySize)
	}
	read := func(store *Store) string {
		t.Helper()
		reply, err := store.ReadGoal(ctx, seam.GoalReadQuery{GoalID: goal.GoalID, PrincipalID: "p", Projection: seam.GoalReadDetail})
		if err != nil {
			t.Fatal(err)
		}
		for i := range reply.Goals {
			reply.Goals[i].UpdatedAt = time.Time{} // the split rewrites the file, so its time moves
		}
		raw, _ := json.Marshal(reply.Goals)
		return string(raw)
	}
	reopened := NewStore(h, originalTarget{}, nil)
	before := read(reopened)
	if n, err := MarkInterruptedAtBoot(h, PreviousExit{}, nil); err != nil || n != 0 {
		t.Fatalf("boot settle: %d, %v", n, err)
	}
	if size := fileBytes(t, h, goal.GoalID); size > 10<<10 {
		t.Fatalf("goal file is %d bytes after the split, was %d", size, legacySize)
	}
	if side := sidecarBytes(t, h, goal.GoalID); side < 30<<10 {
		t.Fatalf("sidecar holds %d bytes; the history was not moved", side)
	}
	fresh := NewStore(h, originalTarget{}, nil)
	if after := read(fresh); after != before {
		t.Fatalf("the detail view changed across the split:\nbefore %.400s\nafter  %.400s", before, after)
	}
	loaded, err := fresh.load(goal.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if len(loaded.body.Memberships) != 300 || loaded.body.Memberships[7].SourceOperationID != "child-op" || loaded.body.Memberships[7].OriginID != "origin-1" {
		t.Fatalf("memberships after the split: %d, first folded %+v", len(loaded.body.Memberships), loaded.body.Memberships[7])
	}
	if len(loaded.body.Repairs) != 1 || loaded.body.Repairs[0].Disposition != "incomplete" {
		t.Fatalf("repairs after the split = %+v, want only the unattributed observation", loaded.body.Repairs)
	}
}

// A save whose goal file never landed (the process died between the sidecar append and the file write) leaves a
// tail in the sidecar. The next start keeps the usage rows in it, which a budget needs, drops the state change
// of the interrupted save, and cuts the file so a later save cannot make it count.
func TestInterruptedSaveKeepsUsageRowsAndDropsTheStateChange(t *testing.T) {
	ctx := context.Background()
	s, h, _ := attributionStore(t, time.Hour)
	goal := lockTestCreate(t, s, "conv-crash")
	reportProgress(t, s, goal, 1)
	g, err := s.load(goal.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	committed, receipts := g.body.HistoryBytes, len(g.body.Receipts)
	var tail []byte
	for _, rec := range []struct {
		list string
		i    int
		v    any
	}{
		{"receipts", receipts, seam.GoalReceipt{ReceiptID: "ghost", GoalID: goal.GoalID}},
		{"memberships", 0, membershipRecord{AttemptID: "kept", GoalRevision: 1, WorkRole: "primary", LinkedAt: time.Now().UTC()}},
	} {
		raw, _ := json.Marshal(rec.v)
		line, _ := lineOf(rec.list, rec.i, raw)
		tail = append(tail, line...)
	}
	tail = append(tail, `{"l":"receipts","i":9`...) // a torn last line
	path := filepath.Join(h.Files.Root(), jobfiles.KindFolder(KindGoal), string(goal.GoalID)+HistoryExt)
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.Write(tail); err != nil {
		t.Fatal(err)
	}
	f.Close()
	restarted := NewStore(h, originalTarget{}, nil)
	got, err := restarted.load(goal.GoalID)
	if err != nil {
		t.Fatal(err)
	}
	if len(got.body.Receipts) != receipts || len(got.body.Memberships) != 1 || got.body.Memberships[0].AttemptID != "kept" {
		t.Fatalf("after the interrupted save: %d receipts (want %d), memberships %+v", len(got.body.Receipts), receipts, got.body.Memberships)
	}
	if data, _ := os.ReadFile(path); strings.Contains(string(data), "ghost") || strings.Contains(string(data), `"i":9`) {
		t.Fatal("the dropped lines are still in the sidecar")
	}
	// The next real save appends after the kept row, and the receipt written then is the real one.
	reportProgress(t, restarted, goal, 2)
	again := NewStore(h, originalTarget{}, nil)
	final, err := again.load(goal.GoalID)
	if err != nil || len(final.body.Receipts) != receipts+1 || len(final.body.Memberships) != 1 || final.body.HistoryBytes <= committed {
		t.Fatalf("after the next save: %d receipts (want %d), %d memberships, committed %d vs %d (err %v)", len(final.body.Receipts), receipts+1, len(final.body.Memberships), final.body.HistoryBytes, committed, err)
	}
	if ev, err := again.ReadGoalWorkEvidence(ctx, "p", goal.GoalID); err != nil || ev.Memberships != 1 {
		t.Fatalf("budget evidence sees %d memberships (err %v)", ev.Memberships, err)
	}
}

// Reading every goal does not list or decode the jobs store once the cache is built: it follows this store's own
// writes, and a goal archived behind its back drops it so the next read is right.
func TestGoalCacheFollowsSavesAndDropsOnForeignChange(t *testing.T) {
	s, h, _ := attributionStore(t, time.Hour)
	created := lockTestCreate(t, s, "conv-cache")
	if gs, err := s.all(); err != nil || len(gs) != 1 {
		t.Fatalf("all() = %d goals, %v", len(gs), err)
	}
	s.cache.mu.Lock()
	built := s.cache.jobs != nil
	s.cache.mu.Unlock()
	if !built {
		t.Fatal("the first read of the goals did not build the cache")
	}
	reportProgress(t, s, created, 1)
	s.cache.mu.Lock()
	cached := s.cache.jobs[string(created.GoalID)]
	s.cache.mu.Unlock()
	disk, err := h.Jobs.Read(string(created.GoalID))
	var a, b bytes.Buffer
	if err != nil || json.Compact(&a, disk.Body) != nil || json.Compact(&b, cached.Body) != nil || a.String() != b.String() || !cached.CreatedAt.Equal(disk.CreatedAt) {
		t.Fatalf("the cache does not hold the goal file as written: err %v, created %v vs %v", err, cached.CreatedAt, disk.CreatedAt)
	}
	if gs, _ := s.all(); len(gs) != 1 || len(gs[0].body.Progress) != 1 {
		t.Fatalf("a read after the save sees %d goals", len(gs))
	}
	// A running goal job cannot be archived (jobfiles refuses), so the goal is stopped first.
	if err := s.mutate(created.GoalID, func(stopped *goal) error { stopped.body.State = seam.GoalStopped; return nil }); err != nil {
		t.Fatal(err)
	}
	if err := h.Jobs.Archive(string(created.GoalID)); err != nil {
		t.Fatal(err)
	}
	if gs, err := s.all(); err != nil || len(gs) != 0 {
		t.Fatalf("after the goal job was archived all() still lists %d goals (%v)", len(gs), err)
	}
}
