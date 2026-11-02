package seam

import "time"

// The host.v1 diagnostics sections. Each is a named wire type owned here and
// generated into TypeScript; the producers in cmd/gormlin and internal/diaghost
// fill these directly, so no section is an untyped map.

// HostSessionDiagnostics is the running session identity.
type HostSessionDiagnostics struct {
	SessionID   string    `json:"session_id"`
	StartedAt   time.Time `json:"started_at"`
	SessionMode string    `json:"session_mode"`
}

// HostLastOperation is the most recent operation the message authority observed.
type HostLastOperation struct {
	OperationID        OpaqueID   `json:"operation_id"`
	TraceID            OpaqueID   `json:"trace_id"`
	CommandID          OpaqueID   `json:"command_id"`
	Outcome            Outcome    `json:"outcome"`
	StartedAt          time.Time  `json:"started_at"`
	TerminalAt         *time.Time `json:"terminal_at"`
	LastStreamSequence *int64     `json:"last_stream_sequence"`
	ErrorCode          Code       `json:"error_code,omitempty"`
}

// HostMetricsDiagnostics is the observed queue depth per admission lane.
type HostMetricsDiagnostics struct {
	BridgeQueues      map[AdmissionLane]QueueDepth `json:"bridge_queues"`
	StartupQueueDepth int                          `json:"startup_queue_depth"`
	// MessageQueues and LastOperation are absent until the normal runtime is composed.
	MessageQueues map[AdmissionLane]QueueDepth `json:"message_queues,omitempty"`
	LastOperation *HostLastOperation           `json:"last_operation,omitempty"`
}

// HostCommandJob is one command job this host currently owns.
type HostCommandJob struct {
	JobID           OpaqueID            `json:"job_id"`
	JobAttemptID    OpaqueID            `json:"job_attempt_id"`
	Owner           HostProcessIdentity `json:"owner"`
	HostID          OpaqueID            `json:"host_id"`
	OperationID     OpaqueID            `json:"operation_id"`
	StandingAgentID OpaqueID            `json:"standing_agent_id"`
	ConversationID  OpaqueID            `json:"conversation_id"`
	ProcessComplete bool                `json:"process_complete"`
	Shutdown        bool                `json:"shutdown"`
}

// HostCommandJobsDiagnostics is the active command-job ownership snapshot.
type HostCommandJobsDiagnostics struct {
	Jobs       []HostCommandJob `json:"jobs"`
	ObservedAt time.Time        `json:"observed_at"`
	Available  bool             `json:"available"`
	Closing    bool             `json:"closing"`
	Truncated  bool             `json:"truncated"`
}

// HostTasksDiagnostics is the host active tasks and startup state.
type HostTasksDiagnostics struct {
	CommandJobs HostCommandJobsDiagnostics `json:"command_jobs"`
	Startup     StartupStatus              `json:"startup"`
}

// HostCommandJobsFrom projects the active-job snapshot onto the wire shape.
func HostCommandJobsFrom(snapshot CommandJobActivitySnapshot) HostCommandJobsDiagnostics {
	jobs := make([]HostCommandJob, 0, len(snapshot.Jobs))
	for _, job := range snapshot.Jobs {
		jobs = append(jobs, HostCommandJob{JobID: job.JobID, JobAttemptID: job.JobAttemptID, Owner: job.Owner,
			HostID: job.HostID, OperationID: job.OperationID, StandingAgentID: job.StandingAgentID,
			ConversationID: job.ConversationID, ProcessComplete: job.ProcessComplete, Shutdown: job.Shutdown})
	}
	return HostCommandJobsDiagnostics{Jobs: jobs, ObservedAt: snapshot.ObservedAt, Available: snapshot.Available,
		Closing: snapshot.Closing, Truncated: snapshot.Truncated}
}

// HostStorageKind says whether a home is one file or one folder.
type HostStorageKind string

const (
	HostStorageFile   HostStorageKind = "file"
	HostStorageFolder HostStorageKind = "folder"
)

// HostStorageHome is one home as it sits on disk: a file size and age, or a
// folder entry count. Error names a home that could not be read.
type HostStorageHome struct {
	Name               string          `json:"name"`
	Path               string          `json:"path"`
	Kind               HostStorageKind `json:"kind"`
	Exists             bool            `json:"exists"`
	Bytes              *int64          `json:"bytes,omitempty"`
	ModifiedAt         *time.Time      `json:"modified_at,omitempty"`
	Entries            *int            `json:"entries,omitempty"`
	EntriesTruncatedAt *int            `json:"entries_truncated_at,omitempty"`
	Note               string          `json:"note,omitempty"`
	Error              string          `json:"error,omitempty"`
}

// HostStorageDiagnostics is the data root, each home, and the journal count.
type HostStorageDiagnostics struct {
	ObservedAt    time.Time         `json:"observed_at"`
	DataRoot      string            `json:"data_root"`
	Homes         []HostStorageHome `json:"homes"`
	JournalFrames *int64            `json:"journal_frames,omitempty"`
	JournalError  string            `json:"journal_error,omitempty"`
}

// HostConfigFileOutcome is the result of one observed gormlin.json occurrence.
type HostConfigFileOutcome string

const (
	ConfigFileNotObserved      HostConfigFileOutcome = "not_observed"
	ConfigFileApplied          HostConfigFileOutcome = "applied"
	ConfigFilePartiallyApplied HostConfigFileOutcome = "partially_applied"
	ConfigFileNotApplied       HostConfigFileOutcome = "not_applied"
	ConfigFileRejected         HostConfigFileOutcome = "rejected"
	ConfigFileUnreadable       HostConfigFileOutcome = "unreadable"
	ConfigFileWaiting          HostConfigFileOutcome = "waiting"
	ConfigFileAbsent           HostConfigFileOutcome = "absent"
	ConfigFileCurrent          HostConfigFileOutcome = "current"
)

// HostConfigFileIssue names one key of gormlin.json that was skipped and why.
type HostConfigFileIssue struct {
	Key    string `json:"key"`
	Cause  string `json:"cause"`
	Detail string `json:"detail"`
}

// HostConfigFileDiagnostics is the latest watched gormlin.json outcome. It
// names keys and reasons, never values.
type HostConfigFileDiagnostics struct {
	Outcome     HostConfigFileOutcome `json:"outcome"`
	Message     string                `json:"message"`
	Sequence    uint64                `json:"sequence"`
	Path        string                `json:"path,omitempty"`
	ObservedAt  *time.Time            `json:"observed_at,omitempty"`
	FileDigest  string                `json:"file_digest,omitempty"`
	Revision    *uint64               `json:"revision,omitempty"`
	CommandID   string                `json:"command_id,omitempty"`
	AppliedKeys []string              `json:"applied_keys"`
	Skipped     []HostConfigFileIssue `json:"skipped"`
}
