package seam

import (
	"encoding/json"
	"testing"
)

// Settings saved before command jobs were deleted instead of archived keep the person's command age.
func TestStorageSettingsReadTheOldCommandKey(t *testing.T) {
	for _, tc := range []struct {
		name, raw string
		want      int
	}{
		{"old key only", `{"archive_command_jobs_after_hours":48,"delete_archived_command_jobs_after_days":30,"archive_work_jobs_after_days":7}`, 48},
		{"old key zero is never", `{"archive_command_jobs_after_hours":0}`, 0},
		{"new key wins", `{"archive_command_jobs_after_hours":48,"delete_command_jobs_after_hours":6}`, 6},
		{"new key only", `{"delete_command_jobs_after_hours":12}`, 12},
	} {
		var got StorageSettings
		if err := json.Unmarshal([]byte(tc.raw), &got); err != nil {
			t.Fatalf("%s: %v", tc.name, err)
		}
		if got.DeleteCommandJobsAfterHours != tc.want {
			t.Errorf("%s: delete_command_jobs_after_hours = %d, want %d", tc.name, got.DeleteCommandJobsAfterHours, tc.want)
		}
	}
	var got StorageSettings
	if err := json.Unmarshal([]byte(`{"archive_command_jobs_after_hours":1,"archive_work_jobs_after_days":7}`), &got); err != nil || got.ArchiveWorkJobsAfterDays != 7 {
		t.Fatalf("the other fields were not read: %+v %v", got, err)
	}
	out, _ := json.Marshal(got)
	if string(out) != `{"delete_command_jobs_after_hours":1,"archive_work_jobs_after_days":7,"archive_transcripts_after_days":0,"delete_archived_work_jobs_after_days":0,"delete_archived_transcripts_after_days":0,"keep_superseded_run_transcripts":false,"delete_finished_worktrees_after_hours":24,"worktree_cleanup_every_hours":6}` {
		t.Fatalf("a save writes the old key again: %s", out)
	}
}
