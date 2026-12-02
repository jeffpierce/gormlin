package seam

import "context"

// SchemaStorage is the one Admin > Storage exchange: read the settings, save
// them, measure sizes, run a cleanup pass now. Action says which.
const SchemaStorage = "gormlin.storage.v1"

// StorageAction is what a StorageRequest asks for.
type StorageAction string

const (
	StorageActionRead  StorageAction = "read"  // query: settings, defaults, whether cleanup is running
	StorageActionSave  StorageAction = "save"  // command: replace the settings (latest wins, no revision)
	StorageActionSizes StorageAction = "sizes" // query: how much room each area takes now
	StorageActionSweep StorageAction = "sweep" // command: run one cleanup pass now
)

// StorageSettings are the retention thresholds. Hours or days as the name says;
// 0 means never. Archiving moves a job's files out of the hot directories as they
// are (nothing is compressed) and gzips a conversation's transcript; both stay
// readable. A finished command job is not archived: its result is already in its
// conversation, so it is deleted (gormlin:199). Every other delete is permanent and
// only ever applies to what is archived.
type StorageSettings struct {
	// DeleteCommandJobsAfterHours is how long after it finished a command job (foreground or background) is deleted.
	// Settings saved before it existed carry archive_command_jobs_after_hours instead (storage_legacy.go).
	DeleteCommandJobsAfterHours int `json:"delete_command_jobs_after_hours"`
	// Archive thresholds: how long after it finished (jobs) or was last written to (transcripts).
	ArchiveWorkJobsAfterDays    int `json:"archive_work_jobs_after_days"` // child, DAG and goal jobs (DAG command records are never archived)
	ArchiveTranscriptsAfterDays int `json:"archive_transcripts_after_days"`
	// Delete thresholds: how long after it was archived. Permanent.
	DeleteArchivedWorkJobsAfterDays    int `json:"delete_archived_work_jobs_after_days"`
	DeleteArchivedTranscriptsAfterDays int `json:"delete_archived_transcripts_after_days"`
	// KeepSupersededRunTranscripts turns the run evidence prune OFF. A run keeps one copy of each conversation's
	// transcript; earlier versions saved a new full copy on every refresh. While this is false (the default, also for
	// settings saved before it existed) the cleanup pass deletes all but the newest copy for each run that has ended.
	KeepSupersededRunTranscripts bool `json:"keep_superseded_run_transcripts"`
	// DeleteFinishedWorktreesAfterHours is how long after a DAG run ended (completed, failed, or stopped and fully
	// settled) its clean worker checkouts are removed; their branches, and so every commit, stay. A checkout with
	// uncommitted or untracked work is kept. Settings saved before it existed get the default (storage_legacy.go).
	DeleteFinishedWorktreesAfterHours int `json:"delete_finished_worktrees_after_hours"`
	// WorktreeCleanupEveryHours is how often that worktree pass runs after the one at startup; 0 means only at startup.
	WorktreeCleanupEveryHours int `json:"worktree_cleanup_every_hours"`
}

// Defaults of the two worktree settings (Jeff 2026-12-01: "Put a cleanup policy in place, my poor hard drive").
const (
	DefaultDeleteFinishedWorktreesAfterHours = 24
	DefaultWorktreeCleanupEveryHours         = 6
)

// StorageFieldProblem names one refused setting and says why in plain words.
type StorageFieldProblem struct {
	Field   string `json:"field"` // the json name of the StorageSettings field
	Message string `json:"message"`
}

// StorageRequest is the Admin > Storage request. Settings is required for save.
type StorageRequest struct {
	Action    StorageAction    `json:"action"`
	CommandID OpaqueID         `json:"command_id,omitempty"`
	Settings  *StorageSettings `json:"settings,omitempty"`
}

// StorageReply answers every StorageRequest. Settings and Defaults are always
// the current stored values. Message is plain words for the person (for example
// that cleanup is not running); Problems is set when a save was refused and
// nothing was stored.
type StorageReply struct {
	Action         StorageAction         `json:"action"`
	Settings       StorageSettings       `json:"settings"`
	Defaults       StorageSettings       `json:"defaults"`
	Saved          bool                  `json:"saved"`
	Changed        []string              `json:"changed"` // json names of the fields a save changed
	Problems       []StorageFieldProblem `json:"problems"`
	SweeperRunning bool                  `json:"sweeper_running"`
	Message        string                `json:"message"`
	Sizes          *StorageSizesReply    `json:"sizes,omitempty"`
	Sweep          *StorageSweepReply    `json:"sweep,omitempty"`
}

// Kinds a sweep reports on (StorageSweepKind.Kind).
const (
	StorageKindCommand    = "command"
	StorageKindChild      = "child"
	StorageKindDAG        = "dag"
	StorageKindGoal       = "goal"
	StorageKindDAGCommand = "dag_command"
	StorageKindTranscript = "transcript"
)

// Reasons an item was left alone (StorageSkipReason.Reason). The sweeper may add
// others; these are the ones the rules in the storage brief name.
const (
	StorageSkipRunning            = "running"
	StorageSkipResourcesRetained  = "resources_retained" // a command an operator resolved while its processes may still exist
	StorageSkipHeld               = "held"
	StorageSkipUndeliveredResult  = "undelivered_result"
	StorageSkipOpenInTab          = "open_in_tab"
	StorageSkipLiveWorker         = "live_worker"
	StorageSkipQueuedMessage      = "queued_message"
	StorageSkipActiveGoal         = "active_goal"
	StorageSkipRunningChildOrDAG  = "running_child_or_dag"
	StorageSkipGoalNotFinished    = "goal_not_finished"
	StorageSkipRunNotTerminal     = "run_not_terminal"
	StorageSkipHeldTask           = "held_task"
	StorageSkipParentNotTerminal  = "parent_not_terminal"
	StorageSkipFailedWillRetry    = "failed_will_retry"
	StorageSkipAlreadyBeingChange = "already_being_changed"
)

// StorageSkipReason counts the items left alone for one reason.
type StorageSkipReason struct {
	Reason string `json:"reason"`
	Count  int    `json:"count"`
}

// StorageSweepKind is what one pass did to one kind of file.
type StorageSweepKind struct {
	Kind        string              `json:"kind"`
	Archived    int                 `json:"archived"`
	Deleted     int                 `json:"deleted"`
	Failed      int                 `json:"failed"` // retried on the next pass
	BytesBefore int64               `json:"bytes_before"`
	BytesAfter  int64               `json:"bytes_after"`
	Skipped     []StorageSkipReason `json:"skipped"`
}

// StorageSweepReply is the result of one cleanup pass (the Run now button, or
// the hourly pass the sweeper logs as 'storage sweep finished').
type StorageSweepReply struct {
	Kinds       []StorageSweepKind `json:"kinds"`
	Archived    int                `json:"archived"`
	Deleted     int                `json:"deleted"`
	Failed      int                `json:"failed"`
	BytesBefore int64              `json:"bytes_before"`
	BytesAfter  int64              `json:"bytes_after"`
	ElapsedMS   int64              `json:"elapsed_ms"`
	Message     string             `json:"message"` // plain words, e.g. 'Nothing was old enough to clean up.'
}

// StorageAreaSize is how much room one area takes.
type StorageAreaSize struct {
	Bytes int64 `json:"bytes"`
	Files int64 `json:"files"`
}

// StorageSizesReply is the current size of each area Admin shows.
type StorageSizesReply struct {
	JobEnvelopes StorageAreaSize `json:"job_envelopes"` // job files in the hot directories
	JobLogs      StorageAreaSize `json:"job_logs"`      // command output logs in the hot directories
	Transcripts  StorageAreaSize `json:"transcripts"`   // conversation transcripts in the hot directories
	Archive      StorageAreaSize `json:"archive"`       // everything archived: job files moved as they are, transcripts gzipped
	// ArchiveExpandedTemp is the temporary uncompressed copies of archived transcripts (transcripts/archive/expanded/),
	// made for readers that need a seekable file and removed again later. It is not part of Archive.
	ArchiveExpandedTemp StorageAreaSize `json:"archive_expanded_temp"`
	ElapsedMS           int64           `json:"elapsed_ms"`
}

// StorageSweeper is the background cleanup service. The Admin route calls it for
// "Run now" and for the sizes; the service itself also runs it after boot and hourly.
// Both calls honour ctx. SweepNow while a pass is already running waits for that
// pass and returns its reply instead of starting a second one.
type StorageSweeper interface {
	SweepNow(ctx context.Context) (StorageSweepReply, error)
	Sizes(ctx context.Context) (StorageSizesReply, error)
}

// StorageSettingsReader gives the sweeper the saved thresholds on every pass, so
// a change in Admin takes effect at the next pass without a restart. A profile
// that never saved any gets the defaults.
type StorageSettingsReader interface {
	ReadStorageSettings(ctx context.Context) (StorageSettings, error)
}

// StorageSettingsControl is the Admin side: read, and replace the thresholds.
// A save is validated, stored and applied to the latest stored configuration (no
// expected revision; the last save wins). Refused fields come back as problems,
// never as a partial store.
type StorageSettingsControl interface {
	StorageSettingsReader
	// DefaultStorageSettings is what a profile that never saved gets; Admin shows it next to each field.
	DefaultStorageSettings() StorageSettings
	SaveStorageSettings(ctx context.Context, settings StorageSettings) (saved StorageSettings, changed []string, problems []StorageFieldProblem, err error)
}
