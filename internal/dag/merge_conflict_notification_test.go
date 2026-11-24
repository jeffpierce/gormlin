package dag

import (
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
