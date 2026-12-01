package seam

import (
	"encoding/json"
	"testing"
)

// Storage settings saved before the worktree keys existed get the defaults
// (24 h, every 6 h), not 0 (never); an explicit 0 is kept.
func TestWorktreeStorageKeysDefaultWhenAbsent(t *testing.T) {
	var old StorageSettings
	if err := json.Unmarshal([]byte(`{"archive_work_jobs_after_days":7}`), &old); err != nil {
		t.Fatal(err)
	}
	if old.DeleteFinishedWorktreesAfterHours != 24 || old.WorktreeCleanupEveryHours != 6 {
		t.Fatalf("absent keys = %d/%d, want 24/6", old.DeleteFinishedWorktreesAfterHours, old.WorktreeCleanupEveryHours)
	}
	var off StorageSettings
	if err := json.Unmarshal([]byte(`{"delete_finished_worktrees_after_hours":0,"worktree_cleanup_every_hours":0}`), &off); err != nil {
		t.Fatal(err)
	}
	if off.DeleteFinishedWorktreesAfterHours != 0 || off.WorktreeCleanupEveryHours != 0 {
		t.Fatalf("explicit 0 = %d/%d", off.DeleteFinishedWorktreesAfterHours, off.WorktreeCleanupEveryHours)
	}
}
