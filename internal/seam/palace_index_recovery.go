package seam

import "context"

// PalaceIndexRecoveryService is an operator-facing observation and replay-only
// port. It never turns a missing saved command into a new mutation.
type PalaceIndexRecoveryService interface {
	ReadRecordedIndexCommands(context.Context, PalaceIndexRecoveryQuery) (PalaceIndexRecoveryPage, error)
	ReplayRecordedIndexCommand(context.Context, PalaceIndexRecordedReplay) (PalaceIndexRun, error)
}

type PalaceIndexRecoveryQuery struct {
	Database      string `json:"database"`
	RunID         string `json:"run_id"`
	Limit         int    `json:"limit,omitempty"`
	Cursor        string `json:"cursor,omitempty"`
	SnapshotToken string `json:"snapshot_token,omitempty"`
}

// Exactly one of Start and Control is set. AppliedAttempt belongs to the
// saved control, not to the requesting GUI, and is verified again on replay.
type PalaceIndexRecordedCommand struct {
	RunID          string              `json:"run_id"`
	Start          *PalaceIndexStart   `json:"start,omitempty"`
	Control        *PalaceIndexControl `json:"control,omitempty"`
	AppliedAttempt int                 `json:"applied_attempt,omitempty"`
}

type PalaceIndexRecoveryPage struct {
	Database             string                       `json:"database"`
	RunID                string                       `json:"run_id"`
	SnapshotToken        string                       `json:"snapshot_token"`
	Records              []PalaceIndexRecordedCommand `json:"records"`
	NextCursor           string                       `json:"next_cursor,omitempty"`
	LegacyRecordsPresent bool                         `json:"legacy_records_present"`
}

type PalaceIndexRecordedReplay struct {
	Database string                     `json:"database"`
	RunID    string                     `json:"run_id"`
	Record   PalaceIndexRecordedCommand `json:"record"`
}
