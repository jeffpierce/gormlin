package jobs

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/jeffpierce/gormlin/internal/jobfiles"
	"github.com/jeffpierce/gormlin/internal/seam"
)

func switchActionFixture(t *testing.T, s *Store, target seam.JobTarget) string {
	t.Helper()
	s.mu.Lock()
	defer s.unlockMutation(func() {})
	b, err := s.load(target)
	if err != nil {
		t.Fatal(err)
	}
	var old string
	err = s.withActions(target, func(dir string) error {
		var err error
		old, err = actionHistoryName(dir)
		if err != nil {
			return err
		}
		return s.switchUnreadableActionHistory(dir, b, old, fmt.Errorf("fixture: temporarily unreadable history"))
	})
	if err != nil {
		t.Fatal(err)
	}
	return old
}

func TestActionPagesTraverseRetainedSegments(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	add := func(id string) seam.JobAction {
		t.Helper()
		result, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: seam.OpaqueID(id), ExpectedRevision: 1})
		if err != nil {
			t.Fatal(err)
		}
		return result.Action
	}
	a := add("a")
	b := add("b")
	switchActionFixture(t, s, job.JobTarget)
	c := add("c")
	d := add("d")
	switchActionFixture(t, s, job.JobTarget)
	e := add("e")
	// A progress update recorded in a later segment belongs to the original
	// admission, even though it has no second admission in that segment.
	if _, err := s.SetAction(ctx, job.JobTarget, a.Receipt.CommandID, job.Owner, seam.JobActionRequested, "requested"); err != nil {
		t.Fatal(err)
	}
	first, err := s.ActionPage(ctx, job.JobTarget, "", 2)
	if err != nil || len(first.Actions) != 2 || first.Actions[0].Receipt.CommandID != "e" || first.Actions[1].Receipt.CommandID != "d" || first.NextCursor == "" {
		t.Fatalf("first page = %+v, %v", first, err)
	}
	// Newer arrivals do not move the saved older-page boundary.
	add("newer")
	second, err := s.ActionPage(ctx, job.JobTarget, first.NextCursor, 2)
	if err != nil || len(second.Actions) != 2 || second.Actions[0].Receipt.CommandID != "c" || second.Actions[1].Receipt.CommandID != "b" || second.NextCursor == "" {
		t.Fatalf("second page = %+v, %v", second, err)
	}
	third, err := s.ActionPage(ctx, job.JobTarget, second.NextCursor, 2)
	if err != nil || len(third.Actions) != 1 || third.Actions[0].Receipt.CommandID != "a" || third.Actions[0].State != seam.JobActionRequested || third.NextCursor != "" {
		t.Fatalf("third page = %+v, %v", third, err)
	}
	for _, pair := range []struct{ got, want seam.JobAction }{{first.Actions[0], e}, {first.Actions[1], d}, {second.Actions[0], c}, {second.Actions[1], b}, {third.Actions[0], a}} {
		if !reflect.DeepEqual(pair.got.Receipt, pair.want.Receipt) {
			t.Fatalf("receipt changed: got %+v want %+v", pair.got.Receipt, pair.want.Receipt)
		}
	}
	if _, err = s.Settle(ctx, job.JobTarget, job.Owner, seam.JobSettlement{Outcome: seam.JobCancelled, ReasonCode: "cancelled", NoProcessCreated: true}); err != nil {
		t.Fatal(err)
	}
	if err = h.Jobs.Archive(string(job.JobID)); err != nil {
		t.Fatal(err)
	}
	s = NewStore(h, nil)
	again, err := s.ActionPage(ctx, job.JobTarget, first.NextCursor, 2)
	if err != nil || len(again.Actions) != 2 || again.Actions[0].Receipt.CommandID != "c" || again.Actions[1].Receipt.CommandID != "b" {
		t.Fatalf("archived reopen = %+v, %v", again, err)
	}
}

func TestActionPageRetainedGapCanRetry(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	for _, id := range []string{"old-a", "old-b"} {
		if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: seam.OpaqueID(id), ExpectedRevision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	old := switchActionFixture(t, s, job.JobTarget)
	if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "new", ExpectedRevision: 1}); err != nil {
		t.Fatal(err)
	}
	var oldPath, hidden string
	if err := h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error {
		oldPath = filepath.Join(dir, old)
		hidden = oldPath + ".fixture-hidden"
		return os.Rename(oldPath, hidden)
	}); err != nil {
		t.Fatal(err)
	}
	page, err := s.ActionPage(ctx, job.JobTarget, "", 10)
	if err != nil || len(page.Actions) == 0 || page.IncompleteReason == "" || page.NextCursor == "" {
		t.Fatalf("gap must remain visible and retryable: %+v, %v", page, err)
	}
	if _, err = s.ActionPage(ctx, job.JobTarget, page.NextCursor, 10); err == nil {
		t.Fatal("unavailable gap did not report a retryable error")
	}
	if err = h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(_ string) error { return os.Rename(hidden, oldPath) }); err != nil {
		t.Fatal(err)
	}
	older, err := s.ActionPage(ctx, job.JobTarget, page.NextCursor, 10)
	if err != nil || len(older.Actions) != 1 || older.Actions[0].Receipt.CommandID != "old-a" || older.NextCursor != "" {
		t.Fatalf("retry should read old data without copied anchor: %+v, %v", older, err)
	}
}

func TestCopiedAnchorUsesPrincipalAndExactReceipt(t *testing.T) {
	anchor := seam.JobAction{Receipt: seam.JobActionReceipt{CommandID: "same", ReceiptID: "first", Actor: seam.JobControlActor{Endpoint: seam.SurfaceEndpoint{PrincipalID: "one"}}}}
	other := anchor
	other.Receipt.Actor.Endpoint.PrincipalID = "two"
	other.Receipt.ReceiptID = "second"
	if skip, err := skipCopiedAnchor(other, &anchor); skip || err != nil {
		t.Fatalf("different principal was treated as copied: %v %v", skip, err)
	}
	if skip, err := skipCopiedAnchor(anchor, &anchor); !skip || err != nil {
		t.Fatalf("exact anchor was not copied: %v %v", skip, err)
	}
	other.Receipt.Actor.Endpoint.PrincipalID = "one"
	if skip, err := skipCopiedAnchor(other, &anchor); skip || err == nil {
		t.Fatalf("different receipt was not reported as conflict: %v %v", skip, err)
	}
}

func TestActionPageTornTailRetriesAfterReachableOlderRows(t *testing.T) {
	ctx := context.Background()
	h, s, job := actionFixture(t)
	add := func(id string) {
		t.Helper()
		if _, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: seam.OpaqueID(id), ExpectedRevision: 1}); err != nil {
			t.Fatal(err)
		}
	}
	add("a")
	add("b")
	switchActionFixture(t, s, job.JobTarget)
	add("c")
	add("d")
	middle := switchActionFixture(t, s, job.JobTarget)
	add("e")
	var path string
	if err := h.Jobs.WithSidecarPath(string(job.JobID), jobfiles.CommandActionsExt, func(dir string) error { path = filepath.Join(dir, middle); return nil }); err != nil {
		t.Fatal(err)
	}
	original, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	f, err := os.OpenFile(path, os.O_APPEND|os.O_WRONLY, 0)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = f.WriteString(`{"phase":`); err != nil {
		t.Fatal(err)
	}
	if err = f.Close(); err != nil {
		t.Fatal(err)
	}
	var ids []seam.OpaqueID
	cursor := ""
	for {
		page, err := s.ActionPage(ctx, job.JobTarget, cursor, 2)
		if err != nil {
			t.Fatal(err)
		}
		for _, action := range page.Actions {
			ids = append(ids, action.Receipt.CommandID)
		}
		position, err := decodeActionCursor(page.NextCursor, job.JobTarget)
		if err != nil {
			t.Fatal(err)
		}
		if position.Gap == "tail" {
			if page.IncompleteReason == "" {
				t.Fatal("torn tail was not qualified")
			}
			cursor = page.NextCursor
			break
		}
		if page.NextCursor == "" {
			t.Fatal("torn tail ended without retry cursor")
		}
		cursor = page.NextCursor
	}
	if !reflect.DeepEqual(ids, []seam.OpaqueID{"e", "d", "c", "b", "a"}) {
		t.Fatalf("reachable rows = %v", ids)
	}
	if _, err = s.ActionPage(ctx, job.JobTarget, cursor, 2); err == nil {
		t.Fatal("unrepaired torn tail did not report error")
	}
	if err = os.WriteFile(path, original, 0o600); err != nil {
		t.Fatal(err)
	}
	recovered, err := s.ActionPage(ctx, job.JobTarget, cursor, 2)
	if err != nil || len(recovered.Actions) == 0 || recovered.Actions[0].Receipt.CommandID != "c" {
		t.Fatalf("retry after repair = %+v %v", recovered, err)
	}
}

func TestUnavailableLaterProgressQualifiesOlderReceipt(t *testing.T) {
	ctx := context.Background()
	_, s, job := actionFixture(t)
	result, err := s.AdmitCancel(ctx, seam.JobCancelCommand{JobTarget: job.JobTarget, CommandID: "original", ExpectedRevision: 1})
	if err != nil {
		t.Fatal(err)
	}
	actions := []seam.JobAction{result.Action}
	origins := map[actionPageKey]string{actionReceiptKey(result.Action.Receipt): defaultActionHistory}
	err = s.actionPageLaterProgress(ctx, job.JobTarget, "history-segment-00000000000000000000000000000000.jsonl", 1, actions, origins)
	if err == nil || actions[0].ProgressObservation != seam.JobProgressPriorUnknown || !reflect.DeepEqual(actions[0].Receipt, result.Action.Receipt) {
		t.Fatalf("unavailable later progress = %+v, %v", actions[0], err)
	}
}
