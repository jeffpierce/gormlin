package seam

// HeartbeatControlAction is the closed set of operations the heartbeat control
// route serves. Queries read; commands change schedules.
type HeartbeatControlAction string

const (
	HeartbeatActionPrepare         HeartbeatControlAction = "prepare"
	HeartbeatActionPrepareExisting HeartbeatControlAction = "prepare_existing"
	HeartbeatActionList            HeartbeatControlAction = "list"
	HeartbeatActionOccurrences     HeartbeatControlAction = "occurrences"
	HeartbeatActionCreate          HeartbeatControlAction = "create"
	HeartbeatActionUpdate          HeartbeatControlAction = "update"
	HeartbeatActionDelete          HeartbeatControlAction = "delete"
	HeartbeatActionRelease         HeartbeatControlAction = "release"
	HeartbeatActionPauseAll        HeartbeatControlAction = "pause_all"
	HeartbeatActionResumeAll       HeartbeatControlAction = "resume_all"
)

// HeartbeatPausedBy says why a disabled schedule is disabled.
type HeartbeatPausedBy string

// HeartbeatExecutionState is the closed set of states an occurrence's
// execution observation reports.
type HeartbeatExecutionState string

const (
	HeartbeatExecEnrolled          HeartbeatExecutionState = "enrolled"
	HeartbeatExecQueued            HeartbeatExecutionState = "queued"
	HeartbeatExecRunning           HeartbeatExecutionState = "running"
	HeartbeatExecOperatorWait      HeartbeatExecutionState = "operator_wait"
	HeartbeatExecCancelling        HeartbeatExecutionState = "cancelling"
	HeartbeatExecCompleted         HeartbeatExecutionState = "completed"
	HeartbeatExecFailed            HeartbeatExecutionState = "failed"
	HeartbeatExecCancelled         HeartbeatExecutionState = "cancelled"
	HeartbeatExecHeld              HeartbeatExecutionState = "held"
	HeartbeatExecInterrupted       HeartbeatExecutionState = "interrupted"
	HeartbeatExecStopped           HeartbeatExecutionState = "stopped"
	HeartbeatExecRemoved           HeartbeatExecutionState = "removed"
	HeartbeatExecDeliveryFailed    HeartbeatExecutionState = "delivery_failed"
	HeartbeatExecUnavailable       HeartbeatExecutionState = "unavailable"
	HeartbeatExecPartial           HeartbeatExecutionState = "partial"
	HeartbeatExecObservationFailed HeartbeatExecutionState = "observation_failed"
)

// HeartbeatExecutionScope says which host an execution observation covers.
type HeartbeatExecutionScope string

const HeartbeatScopeThisHost HeartbeatExecutionScope = "this_host"

// HeartbeatControlRequest is the page's heartbeat query or command. Reads use
// Action with the identity and paging fields; commands carry exactly the one
// body their action names, and the route refuses any other combination.
type HeartbeatControlRequest struct {
	Action     HeartbeatControlAction   `json:"action"`
	AgentID    OpaqueID                 `json:"standing_agent_id,omitempty"`
	ScheduleID OpaqueID                 `json:"schedule_id,omitempty"`
	Cursor     string                   `json:"cursor,omitempty"`
	Limit      int                      `json:"limit,omitempty"`
	Create     *HeartbeatScheduleCreate `json:"create,omitempty"`
	Update     *HeartbeatScheduleUpdate `json:"update,omitempty"`
	Delete     *HeartbeatScheduleDelete `json:"delete,omitempty"`
	Release    *HeartbeatReleaseCommand `json:"release,omitempty"`
}

// HeartbeatControlReply answers one heartbeat control request. Only the fields
// its action produces are present: prepare and prepare_existing return
// Prepared; list returns SchedulePage; occurrences returns OccurrencePage;
// create and update return Schedule; delete returns ScheduleID; release returns
// Occurrence; pause_all and resume_all return Result. Commands echo CommandID.
type HeartbeatControlReply struct {
	SchemaVersion  string                   `json:"schema_version"`
	Action         HeartbeatControlAction   `json:"action"`
	CommandID      OpaqueID                 `json:"command_id,omitempty"`
	ScheduleID     OpaqueID                 `json:"schedule_id,omitempty"`
	Prepared       *HeartbeatPrepared       `json:"prepared,omitempty"`
	SchedulePage   *HeartbeatSchedulePage   `json:"schedule_page,omitempty"`
	OccurrencePage *HeartbeatOccurrencePage `json:"occurrence_page,omitempty"`
	Schedule       *HeartbeatSchedule       `json:"schedule,omitempty"`
	Occurrence     *HeartbeatOccurrence     `json:"occurrence,omitempty"`
	Result         *HeartbeatBulkResult     `json:"result,omitempty"`
}
