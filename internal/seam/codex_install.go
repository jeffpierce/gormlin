package seam

import "context"

const CodexInstallSchema = "gormlin.codex.install.v1"

type CodexInstallAction string

const (
	CodexInstallActionInstall CodexInstallAction = "install"
	CodexInstallActionRead    CodexInstallAction = "read"
	CodexInstallActionCancel  CodexInstallAction = "cancel"
)

type CodexInstallState string

const (
	CodexInstallIdle           CodexInstallState = "idle"
	CodexInstallStarting       CodexInstallState = "starting"
	CodexInstallRunning        CodexInstallState = "running"
	CodexInstallCancelling     CodexInstallState = "cancelling"
	CodexInstallDone           CodexInstallState = "done"
	CodexInstallFailed         CodexInstallState = "failed"
	CodexInstallCancelled      CodexInstallState = "cancelled"
	CodexInstallAlreadyPresent CodexInstallState = "already_present"
)

type CodexInstallCause string

const (
	CodexInstallCauseUnavailable           CodexInstallCause = "installer_unavailable"
	CodexInstallCauseUnsupportedOS         CodexInstallCause = "unsupported_os"
	CodexInstallCauseLaunchFailed          CodexInstallCause = "launch_failed"
	CodexInstallCauseWaitFailed            CodexInstallCause = "process_observation_failed"
	CodexInstallCauseTerminationFailed     CodexInstallCause = "termination_failed"
	CodexInstallCauseExitNonzero           CodexInstallCause = "installer_exit_nonzero"
	CodexInstallCauseExecutableNotObserved CodexInstallCause = "codex_executable_not_observed"
	CodexInstallCauseDiscoveryUnavailable  CodexInstallCause = "codex_discovery_unavailable"
	CodexInstallCauseCancelled             CodexInstallCause = "cancelled"
	CodexInstallCauseShutdown              CodexInstallCause = "host_shutdown"
	CodexInstallCauseInvalidAction         CodexInstallCause = "invalid_action"
	CodexInstallCauseMissingCommandID      CodexInstallCause = "missing_command_id"
	CodexInstallCauseUnknownOperation      CodexInstallCause = "unknown_operation"
	CodexInstallCauseHostClosed            CodexInstallCause = "host_closed"
)

// CodexInstallRequest contains only action and, for cancellation, the exact
// command_id minted by the host. Install requests carry no host operation ID.
type CodexInstallRequest struct {
	Action    CodexInstallAction `json:"action"`
	CommandID OpaqueID           `json:"command_id,omitempty"`
}

// CodexInstallObservation is the current or most recent process-local result.
// Optional values remain absent until their facts are observed.
type CodexInstallObservation struct {
	SchemaVersion    string                   `json:"schema_version"`
	CommandID        OpaqueID                 `json:"command_id,omitempty"`
	State            CodexInstallState        `json:"state"`
	StartedAt        string                   `json:"started_at,omitempty"`
	ObservedAt       string                   `json:"observed_at"`
	ExitCode         *int64                   `json:"exit_code,omitempty"`
	DurationMS       *int64                   `json:"duration_ms,omitempty"`
	TerminationError string                   `json:"termination_error,omitempty"`
	ProcessError     string                   `json:"process_error,omitempty"`
	CauseType        CodexInstallCause        `json:"cause_type,omitempty"`
	CodexFound       *bool                    `json:"codex_found,omitempty"`
	CodexPath        string                   `json:"codex_path,omitempty"`
	DiscoveryCause   CredentialDiscoveryCause `json:"discovery_cause,omitempty"`
}

// CodexInstaller owns one current/last install observation and its contained
// process. Close settles that exact owned process tree before returning.
type CodexInstaller interface {
	Install(context.Context) (CodexInstallObservation, error)
	Read(context.Context) (CodexInstallObservation, error)
	Cancel(context.Context, OpaqueID) (CodexInstallObservation, error)
	Close() error
}

type CodexInstallError struct {
	Cause CodexInstallCause
	Err   error
}

func (e CodexInstallError) Error() string { return string(e.Cause) }
func (e CodexInstallError) Unwrap() error { return e.Err }
