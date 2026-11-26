package seam

import "encoding/json"

// UnmarshalJSON reads StorageSettings as saved, including settings saved before command jobs were deleted instead
// of archived (gormlin:199). Those carry archive_command_jobs_after_hours, the age at which a finished command job
// left the hot folder; it becomes delete_command_jobs_after_hours when that key is absent, so a person who set it
// (or set it to 0, never) keeps their choice. Their delete_archived_command_jobs_after_days has nothing left to
// delete and is dropped; the next save writes neither old key.
func (s *StorageSettings) UnmarshalJSON(raw []byte) error {
	type plain StorageSettings
	var current plain
	if err := json.Unmarshal(raw, &current); err != nil {
		return err
	}
	var keys struct {
		Delete *int `json:"delete_command_jobs_after_hours"`
		Legacy *int `json:"archive_command_jobs_after_hours"`
	}
	if err := json.Unmarshal(raw, &keys); err != nil {
		return err
	}
	if keys.Delete == nil && keys.Legacy != nil {
		current.DeleteCommandJobsAfterHours = *keys.Legacy
	}
	*s = StorageSettings(current)
	return nil
}
