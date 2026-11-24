package dag

import (
	"context"
	"errors"
	"testing"

	"github.com/jeffpierce/gormlin/internal/seam"
)

func TestMergeConflictNotificationSnapshotAndExactSettlement(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	pending, err := f.store.MergeConflictNotifications(f.ctx, f.key.RunID)
	if err != nil || len(pending) != 1 || pending[0].MergeConflictKey != f.key ||
		pending[0].Base.Repo != f.repo || pending[0].Pair.Into == "" || pending[0].Pair.Tip == "" ||
		len(pending[0].Pair.Files) != 1 || pending[0].Pair.Files[0] != "clash.txt" {
		t.Fatalf("pending notifications = %+v, err = %v", pending, err)
	}
	n := pending[0]
	reopened := &Store{homes: f.store.homes, log: f.store.log}
	after, err := reopened.MergeConflictNotifications(f.ctx, f.key.RunID)
	if err != nil || len(after) != 1 || after[0].NotificationID() != n.NotificationID() {
		t.Fatalf("reopened notifications = %+v, err = %v", after, err)
	}
	wrong := n.Owner
	wrong.Principal = "not-the-run-principal"
	if err := reopened.SettleMergeConflictNotification(f.ctx, f.key, wrong, "wake", "claimed"); mergeResolutionCause(err) != "merge_conflict_owner_changed" {
		t.Fatalf("wrong authority settled the wake: %v", err)
	}
	if err := reopened.SettleMergeConflictNotification(f.ctx, f.key, n.Owner, "wake", "pending"); err == nil {
		t.Fatal("pending inbox publication settled the wake")
	}
	if err := reopened.SettleMergeConflictNotification(f.ctx, f.key, n.Owner, "wake", "claimed"); err != nil {
		t.Fatal(err)
	}
	reopened = &Store{homes: f.store.homes, log: f.store.log}
	after, err = reopened.MergeConflictNotifications(f.ctx, f.key.RunID)
	if err != nil || len(after) != 0 {
		t.Fatalf("settled notifications = %+v, err = %v", after, err)
	}
	if _, err := reopened.stopRun(f.ctx, seam.DAGTaskCommand{RunID: f.key.RunID, CommandID: "stop"}); err != nil {
		t.Fatal(err)
	}
	if err := reopened.CheckMergeConflictNotification(f.ctx, f.key, n.Owner); mergeResolutionCause(err) != "run_stop_requested" {
		t.Fatalf("late notification bypassed the stopped run: %v", err)
	}
}

func TestTaggedMergeHoldReopensSettledNoticeAndFencesOldResolution(t *testing.T) {
	f := newMergeResolutionFixture(t, false)
	if err := f.store.mutate(f.key.RunID, func(run *runDoc) error {
		run.GoalID, run.GoalRevision = "", 0
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	old := MergeConflictOwner{Principal: f.run.Principal, Parent: f.run.Parent}
	notOwner := errors.New("caller no longer owns the hold")
	f.qualify = func(_ context.Context, owner MergeConflictOwner) error {
		if owner != old {
			return notOwner
		}
		return nil
	}
	req := f.resolution(f.key, "prior-owner-resolution")
	if err := f.store.SettleMergeConflictNotification(f.ctx, f.key, old, "old-wake", "claimed"); err != nil {
		t.Fatal(err)
	}
	tag := seam.GoalRunTag{RunID: f.key.RunID, GoalID: "new-goal", GoalRevision: 4, PrincipalID: "owner", OperationID: "tag-operation"}
	if got, err := f.store.TagRunToGoal(f.ctx, tag); err != nil || !got.Added {
		t.Fatalf("tag = %+v, %v", got, err)
	}
	reopened := &Store{homes: f.store.homes, log: f.store.log}
	pending, err := reopened.MergeConflictNotifications(f.ctx, f.key.RunID)
	if err != nil || len(pending) != 1 || pending[0].TagOperationID != tag.OperationID || pending[0].Owner.GoalID != tag.GoalID {
		t.Fatalf("handoff obligation after reload: %+v, %v", pending, err)
	}
	if err := reopened.SettleMergeConflictNotification(f.ctx, f.key, old, "old-wake", "claimed"); mergeResolutionCause(err) != "merge_conflict_owner_changed" {
		t.Fatalf("old claim closed the goal obligation: %v", err)
	}
	if _, err := reopened.ResolveMergeConflict(f.ctx, req, f.qualify); !errors.Is(err, notOwner) {
		t.Fatalf("former owner resolved after attribution: %v", err)
	}
	owner := pending[0].Owner
	if err := reopened.SettleMergeConflictNotification(f.ctx, f.key, owner, "goal-wake", "claimed"); err != nil {
		t.Fatal(err)
	}
	if got, err := reopened.TagRunToGoal(f.ctx, tag); err != nil || got.Added {
		t.Fatalf("tag replay = %+v, %v", got, err)
	}
	reopened = &Store{homes: f.store.homes, log: f.store.log}
	if pending, err := reopened.MergeConflictNotifications(f.ctx, f.key.RunID); err != nil || len(pending) != 0 {
		t.Fatalf("settled goal obligation replayed: %+v, %v", pending, err)
	}
	qualifyCurrent := func(_ context.Context, actual MergeConflictOwner) error {
		if actual != owner || actual.GoalID != tag.GoalID {
			return notOwner
		}
		return nil
	}
	req.OperationID = "goal-resolution"
	if resolution, err := reopened.ResolveMergeConflict(f.ctx, req, qualifyCurrent); err != nil || resolution.Outcome != "start_ready" {
		t.Fatalf("current owner could not continue from the existing commit: %+v, %v", resolution, err)
	}
	if _, err := reopened.ResolveMergeConflict(f.ctx, req, qualifyCurrent); mergeResolutionCause(err) != "merge_conflict_stale" {
		t.Fatalf("same hold could be resolved twice: %v", err)
	}
}
